import { createServer } from "node:http";
import { readFile, stat } from "node:fs/promises";
import { extname, join, normalize } from "node:path";
import { randomUUID, timingSafeEqual } from "node:crypto";
import { fileURLToPath } from "node:url";
import {
  ControlWebSessionStore,
  WebSessionStore,
  csrfCookie,
  hashPassword,
  parseAuthUsers,
  parseCookies,
  requiresCSRF,
  sessionCookie,
  verifyPassword,
} from "./auth.mjs";

const root = normalize(fileURLToPath(new URL("../dist/", import.meta.url)));
const port = Number(process.env.PORT || 3000);
const bridgeEnabled = process.env.PASSPORT_WEB_DEV_BRIDGE_ENABLED === "true";
const gatewayURL = (process.env.PASSPORT_GATEWAY_URL || "http://gateway:8080").replace(/\/$/, "");
const controlURL = (process.env.PASSPORT_CONTROL_URL || "http://control-api:8081").replace(/\/$/, "");
const policyURL = (process.env.PASSPORT_POLICY_URL || "http://policy:8082").replace(/\/$/, "");
const internalToken = process.env.TP_INTERNAL_SERVICE_TOKEN || "";
const production = process.env.PASSPORT_ENV === "production";
const ttlSeconds = Math.min(7 * 24 * 60 * 60, Math.max(1, Number(process.env.PASSPORT_WEB_SESSION_TTL_SECONDS || 28_800)));
const authUsers = parseAuthUsers(process.env.PASSPORT_WEB_AUTH_USERS_B64 || "");
const usersByEmail = new Map(authUsers.map((user) => [user.email, user]));
const usersByID = new Map(authUsers.map((user) => [user.user_id, user]));
const sessionBackend = process.env.PASSPORT_WEB_SESSION_BACKEND || "control";
const allowMemorySessions = process.env.PASSPORT_WEB_ALLOW_MEMORY_SESSIONS === "true";
if (!new Set(["control", "memory"]).has(sessionBackend)) throw new Error("PASSPORT_WEB_SESSION_BACKEND must be control or memory");
if (sessionBackend === "memory" && (production || !allowMemorySessions)) {
  throw new Error("memory sessions require an explicit development-only opt-in");
}
const sessions = sessionBackend === "control"
  ? new ControlWebSessionStore({ controlURL, internalToken, ttlSeconds })
  : new WebSessionStore({ ttlMs: ttlSeconds * 1000 });
const dummyPasswordHash = hashPassword("not-a-real-user-password");
const relayStates = new Map();
const loginAttempts = new Map();
const mime = { ".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8" };

class BridgeError extends Error {
  constructor(status, message) {
    super(message);
    this.status = status;
  }
}

function sendJSON(response, status, value, headers = {}) {
  response.writeHead(status, { "content-type": "application/json; charset=utf-8", "cache-control": "no-store", ...headers });
  response.end(JSON.stringify(value));
}

async function readJSON(request) {
  const chunks = [];
  let size = 0;
  for await (const chunk of request) {
    size += chunk.length;
    if (size > 64 * 1024) throw new BridgeError(413, "请求体过大");
    chunks.push(chunk);
  }
  if (chunks.length === 0) return {};
  try {
    return JSON.parse(Buffer.concat(chunks).toString("utf8"));
  } catch {
    throw new BridgeError(400, "请求体必须是 JSON");
  }
}

async function fetchJSON(url, init = {}) {
  const response = await fetch(url, { ...init, signal: AbortSignal.timeout(15_000) });
  const text = await response.text();
  let value = {};
  try { value = text ? JSON.parse(text) : {}; } catch { value = {}; }
  if (!response.ok) throw new BridgeError(response.status, value?.error?.message || `上游返回 ${response.status}`);
  return value;
}

function sameToken(left, right) {
  const a = Buffer.from(String(left || ""));
  const b = Buffer.from(String(right || ""));
  return a.length === b.length && a.length > 0 && timingSafeEqual(a, b);
}

function sameOrigin(request) {
  const origin = request.headers.origin;
  if (!origin) return true;
  const forwardedProto = String(request.headers["x-forwarded-proto"] || "").split(",")[0].trim();
  const protocol = forwardedProto || (production ? "https" : "http");
  return origin === `${protocol}://${request.headers.host}`;
}

function cookieTokens(request) {
  const cookies = parseCookies(request.headers.cookie);
  return { session: cookies.get("tp_session") || "", csrf: cookies.get("tp_csrf") || "" };
}

function clearSessionCookies() {
  return [
    sessionCookie("", { secure: production, maxAge: 0 }),
    csrfCookie("", { secure: production, maxAge: 0 }),
  ];
}

async function currentSession(request) {
  const tokens = cookieTokens(request);
  const session = await sessions.read(tokens.session, tokens.csrf);
  if (!session) return null;
  const user = usersByID.get(session.identity.user_id);
  session.identity = Object.freeze({ ...session.identity, ...(user ? { email: user.email, display_name: user.display_name } : {}) });
  return session;
}

async function requireSession(request) {
  const session = await currentSession(request);
  if (!session) throw new BridgeError(401, "请先登录或重新登录");
  return session;
}

function requireCSRF(request, session) {
  if (requiresCSRF(request.method) && !sameToken(request.headers["x-csrf-token"], session.csrfToken)) {
    throw new BridgeError(403, "CSRF 校验失败");
  }
}

function identityKey(identity) {
  return `${identity.tenant_id}:\0${identity.user_id}`;
}

function relayState(session) {
  return relayStates.get(identityKey(session.identity)) || { secret: "", id: "" };
}

function assertModelAccess(session) {
  if (session.identity.role === "platform_ops") throw new BridgeError(403, "平台运营角色不得调用租户模型或签发 Relay Key");
}

function checkLoginRate(request, email, success = false) {
  const key = `${request.socket.remoteAddress || "unknown"}:${email}`;
  if (success) {
    loginAttempts.delete(key);
    return;
  }
  const now = Date.now();
  const current = loginAttempts.get(key);
  const value = !current || current.resetAt <= now ? { count: 0, resetAt: now + 5 * 60_000 } : current;
  value.count += 1;
  loginAttempts.set(key, value);
  if (value.count > 5) throw new BridgeError(429, "登录尝试过多，请稍后重试");
}

async function issueControlSession(identity) {
  if (!internalToken) throw new BridgeError(503, "Web 内部服务凭据未配置");
  return fetchJSON(`${controlURL}/internal/v1/browser-sessions`, {
    method: "POST",
    headers: { "content-type": "application/json", "x-internal-service-token": internalToken },
    body: JSON.stringify({ tenant_id: identity.tenant_id, user_id: identity.user_id, role: identity.role }),
  });
}

async function controlRequest(session, path, init = {}) {
  return fetchJSON(`${controlURL}${path}`, {
    ...init,
    headers: { "content-type": "application/json", authorization: `Bearer ${session.controlToken}`, ...init.headers },
  });
}

async function revokeRelayKey(session) {
  const key = identityKey(session.identity);
  const state = relayStates.get(key);
  if (!state?.id) return;
  try {
    await controlRequest(session, `/api/relay-keys/${state.id}`, { method: "DELETE" });
  } finally {
    relayStates.delete(key);
  }
}

function protocolRequest(protocol, secret) {
  if (protocol === "responses") return { path: "/v1/responses", headers: { authorization: `Bearer ${secret}` }, body: { model: "smart-auto", input: "Release 0 浏览器闭环验证", stream: false } };
  if (protocol === "chat") return { path: "/v1/chat/completions", headers: { authorization: `Bearer ${secret}` }, body: { model: "smart-auto", messages: [{ role: "user", content: "Release 0 浏览器闭环验证" }], stream: false } };
  if (protocol === "messages") return { path: "/v1/messages", headers: { "x-api-key": secret, "anthropic-version": "2023-06-01" }, body: { model: "smart-auto", max_tokens: 64, messages: [{ role: "user", content: "Release 0 浏览器闭环验证" }], stream: false } };
  throw new BridgeError(400, "不支持的协议");
}

const scenarioCapabilities = {
  chat: { alias: "smart-auto", blocks: [{ role: "user", type: "text", text: "catalog evaluation" }], tools: false },
  code: { alias: "free-mid", blocks: [{ role: "user", type: "text", text: "catalog evaluation" }], tools: true },
  longform: { alias: "free-brain", blocks: [{ role: "user", type: "text", text: "catalog evaluation" }], tools: false },
  vision: { alias: "free-vision", blocks: [{ role: "user", type: "text", text: "catalog evaluation" }, { role: "user", type: "image", data_ref: "catalog-evaluation" }], tools: false },
  image: { alias: "free-image", blocks: [{ role: "user", type: "text", text: "catalog evaluation" }], tools: false },
  asr: { alias: "free-asr", blocks: [{ role: "user", type: "audio", data_ref: "catalog-evaluation" }], tools: false },
  embedding: { alias: "free-embed", blocks: [{ role: "user", type: "text", text: "catalog evaluation" }], tools: false },
  rerank: { alias: "free-rerank", blocks: [{ role: "user", type: "text", text: "catalog evaluation" }], tools: false },
};

async function evaluatePolicy(session, scenario = "chat") {
  const spec = scenarioCapabilities[scenario] || scenarioCapabilities.chat;
  const catalogPayload = await controlRequest(session, "/api/catalog");
  const model = (Array.isArray(catalogPayload.data) ? catalogPayload.data : []).find((item) => item.model_id === spec.alias);
  const unsupportedRuntime = model?.availability === "unavailable" || scenario === "asr" || scenario === "embedding" || !model;
  if (unsupportedRuntime) {
    const code = model?.availability === "unavailable" ? "MODEL_ALIAS_UNAVAILABLE" : "SMART_ROUTE_NOT_IMPLEMENTED";
    const message = model?.availability === "unavailable" ? "目录没有该别名的可用运行态" : "目录能力存在，但尚未接入 smart-auto 策略路由";
    return {
      request_id: `req_ui_${randomUUID().replaceAll("-", "")}`,
      scenario,
      model_alias: spec.alias,
      selected: null,
      candidates: [{ id: spec.alias, provider_id: model?.provider_id || "unassigned", model: spec.alias, eligible: false, score: null, score_breakdown: {}, reasons: [{ code, message }], latency_ms: null, quota: null, training_data_use: model?.training_data_use || "unknown", cost_mode: "unknown" }],
      fallback_chain: [],
      error: { code, message, retryable: false },
      source: "catalog_precheck",
    };
  }
  const requestID = `req_ui_${randomUUID().replaceAll("-", "")}`;
  const canonical = {
    request_id: requestID,
    tenant_id: session.identity.tenant_id,
    user_id: session.identity.user_id,
    ingress_protocol: "openai_responses",
    model_alias: spec.alias,
    blocks: spec.blocks,
    tools: spec.tools ? [{ name: "catalog_tool", input_schema: { type: "object", properties: {} } }] : [],
    stream: false,
    policy: { free_only: true, max_cost_microunits: 0, compatibility_mode: "strict", deadline_ms: 30000, max_attempts: 3, training_allowed: false },
  };
  const result = await fetchJSON(`${policyURL}/internal/v1/routes/evaluate`, {
    method: "POST",
    headers: { "content-type": "application/json", "x-internal-service-token": internalToken },
    body: JSON.stringify({ request: canonical }),
  });
  const compactCandidate = (evaluation) => ({
    id: evaluation.candidate?.id || "",
    provider_id: evaluation.candidate?.provider_id || "",
    model: evaluation.candidate?.model || "",
    eligible: Boolean(evaluation.eligible),
    score: evaluation.score?.total ?? null,
    score_breakdown: evaluation.score || {},
    reasons: Array.isArray(evaluation.rejections) ? evaluation.rejections.map((item) => ({ code: item.code, message: item.message })) : [],
    latency_ms: evaluation.candidate?.latency_ms ?? null,
    quota: evaluation.candidate?.quota ? { dimension: evaluation.candidate.quota.dimension, remaining: evaluation.candidate.quota.remaining, reserved: evaluation.candidate.quota.reserved, confidence: evaluation.candidate.quota.confidence } : null,
    training_data_use: evaluation.candidate?.training_data_use || "unknown",
    cost_mode: evaluation.candidate?.cost_mode || "unknown",
  });
  return {
    request_id: result.request_id || requestID,
    scenario,
    model_alias: spec.alias,
    selected: result.selected ? { id: result.selected.id, provider_id: result.selected.provider_id, model: result.selected.model } : null,
    candidates: Array.isArray(result.evaluations) ? result.evaluations.map(compactCandidate) : [],
    fallback_chain: Array.isArray(result.fallback_chain) ? result.fallback_chain : [],
    error: result.error ? { code: result.error.code, message: result.error.message, retryable: result.error.retryable } : null,
    source: "policy_engine",
  };
}

function responseText(payload) {
  if (typeof payload.output_text === "string") return payload.output_text;
  for (const item of Array.isArray(payload.output) ? payload.output : []) {
    for (const part of Array.isArray(item.content) ? item.content : []) {
      if (typeof part.text === "string") return part.text;
    }
  }
  return "模型已返回结果，请在调用回执中核对本次路由。";
}

async function auditCopilot(session, tool, status) {
  try {
    await controlRequest(session, "/api/audit-events", {
      method: "POST",
      body: JSON.stringify({ type: `copilot.${status}`, resource_id: tool }),
    });
  } catch {}
}

function rejectsSensitiveChat(message) {
  return /(?:sk-[a-z0-9_-]{12,}|bearer\s+[a-z0-9._-]{12,}|cookie\s*[:=]|password\s*[:=]|密码\s*[:：])/i.test(message);
}

async function copilotReply(session, input) {
  const message = String(input.message || "").trim();
  if (!message || message.length > 2000) throw new BridgeError(400, "问题不能为空且不能超过 2000 字");
  if (rejectsSensitiveChat(message)) throw new BridgeError(400, "请不要在助手中输入 API Key、密码、Cookie 或登录态");
  let tool = "guide_onboarding";
  let reply;
  let action = null;
  let proposal = null;
  const lower = message.toLowerCase();

  if (/回执|receipt/.test(lower)) {
    tool = "read_receipts";
    const payload = await controlRequest(session, "/api/receipts");
    const items = Array.isArray(payload.data) ? payload.data : [];
    const success = items.filter((item) => item.status === "success").length;
    reply = items.length ? `当前账号有 ${items.length} 条可见回执，其中 ${success} 条成功。可以打开“调用回执”查看回退链、缓存和反事实成本。` : "当前账号还没有真实调用回执。先在 API 测试台完成一次调用，系统才会生成可核验证据。";
    action = { type: "navigate", view: "receipts", label: "打开调用回执" };
  } else if (/模型|目录|能力|场景|catalog/.test(lower)) {
    tool = "read_catalog";
    const payload = await controlRequest(session, "/api/catalog");
    const items = Array.isArray(payload.data) ? payload.data : [];
    const available = items.filter((item) => item.availability === "live" || item.availability === "mock").length;
    reply = `目录当前返回 ${items.length} 个标准别名，其中 ${available} 个有本地可验证运行态。mock 只证明闭环，不代表真实供应商容量。`;
    action = { type: "navigate", view: "scenarios", label: "打开场景选型" };
  } else if (/路由|为什么|选择|route/.test(lower)) {
    tool = "read_policy_evaluation";
    const evaluation = await evaluatePolicy(session, String(input.scenario || "chat"));
    reply = evaluation.selected ? `策略引擎选择了 ${evaluation.selected.provider_id} / ${evaluation.selected.model}，并返回了 ${evaluation.candidates.length} 个候选的评分或阻断原因。` : `策略引擎没有选出可用免费路线：${evaluation.error?.message || "候选均被硬过滤"}。`;
    action = { type: "navigate", view: "routing", label: "查看路由解释" };
  } else if (/连接|api key|byok|接入/.test(lower)) {
    tool = "guide_connection";
    reply = "我可以带你完成 BYOK：只提交本人或组织授权的 API Key，不要提供密码、Cookie、验证码或消费者订阅登录态。";
    action = { type: "navigate", view: "sources", label: "打开算力接入" };
  } else if (/预算|策略|启用|停用|共享池|钱包|付费/.test(lower)) {
    tool = "propose_policy_change";
    reply = "我已经整理成一张待确认提案。Release 0 不会自动修改策略，也不会开放付费回退、共享池或钱包。";
    proposal = { id: `proposal_${randomUUID()}`, title: "策略变更提案", summary: "保持 free_only=true、max_cost=0；仅记录人工复核意图，不执行写入。", requires_confirmation: true, executable: false };
  } else {
    const currentRelay = relayState(session);
    if (!currentRelay.secret) {
      const payload = await controlRequest(session, "/api/passport/connections");
      const count = Array.isArray(payload.data) ? payload.data.length : 0;
      reply = count === 0 ? "先从一个本人 BYOK 连接开始。我会保留六步入门检查，但现在你也可以直接用自然语言问我。" : "连接已经存在。下一步生成本次会话 Relay Key，之后我会通过平台自己的 smart-auto 路由回答。";
      action = { type: "navigate", view: count === 0 ? "sources" : "playground", label: count === 0 ? "添加第一个连接" : "生成 Relay Key" };
    } else {
      tool = "model_smart_auto";
      const payload = await fetchJSON(`${gatewayURL}/v1/responses`, {
        method: "POST",
        headers: { "content-type": "application/json", authorization: `Bearer ${currentRelay.secret}` },
        body: JSON.stringify({ model: "smart-auto", input: message, stream: false }),
      });
      reply = responseText(payload);
    }
  }
  await auditCopilot(session, tool, "tool_completed");
  return { reply, tool, action, proposal };
}
const adminResources = new Map([
  ["providers", "/api/admin/providers"],
  ["connections", "/api/admin/connections"],
  ["channels", "/api/admin/channels"],
  ["tenants", "/api/admin/tenants"],
  ["operations", "/api/admin/operations"],
  ["security", "/api/admin/security/events"],
  ["receipts", "/api/admin/receipts"],
]);

async function handleAuth(request, response, requestURL) {
  const pathname = requestURL.pathname;
  if (pathname === "/auth/session" && request.method === "GET") {
    const session = await currentSession(request);
    if (!session) {
      sendJSON(response, 200, { authenticated: false, configured: authUsers.length > 0 }, { "set-cookie": clearSessionCookies() });
      return;
    }
    sendJSON(response, 200, { authenticated: true, configured: true, identity: session.identity, csrf_token: session.csrfToken, expires_at: new Date(session.expiresAt).toISOString() });
    return;
  }

  if (pathname === "/auth/login" && request.method === "POST") {
    if (!sameOrigin(request)) throw new BridgeError(403, "来源校验失败");
    if (authUsers.length === 0) throw new BridgeError(503, "尚未配置邀请账号");
    const input = await readJSON(request);
    const email = String(input.email || "").trim().toLowerCase();
    const user = usersByEmail.get(email);
    const valid = verifyPassword(String(input.password || ""), user?.password_hash || dummyPasswordHash);
    if (!user || !valid) {
      checkLoginRate(request, email);
      throw new BridgeError(401, "邮箱或密码错误");
    }
    checkLoginRate(request, email, true);
    const upstream = await issueControlSession(user);
    const identity = { ...upstream.identity, email: user.email, display_name: user.display_name };
    const created = await sessions.create(identity, upstream.token);
    sendJSON(response, 200, { authenticated: true, identity, csrf_token: created.session.csrfToken, expires_at: new Date(created.session.expiresAt).toISOString() }, {
      "set-cookie": [
        sessionCookie(created.token, { secure: production, maxAge: ttlSeconds }),
        csrfCookie(created.session.csrfToken, { secure: production, maxAge: ttlSeconds }),
      ],
    });
    return;
  }

  if (pathname === "/auth/logout" && request.method === "POST") {
    if (!sameOrigin(request)) throw new BridgeError(403, "来源校验失败");
    const session = await requireSession(request);
    requireCSRF(request, session);
    try { await revokeRelayKey(session); } catch {}
    await sessions.delete(cookieTokens(request).session);
    sendJSON(response, 200, { authenticated: false }, { "set-cookie": clearSessionCookies() });
    return;
  }

  const invitation = pathname.match(/^\/auth\/invitations\/([^/]+)\/accept$/);
  if (invitation && request.method === "POST") {
    if (!sameOrigin(request)) throw new BridgeError(403, "来源校验失败");
    const token = decodeURIComponent(invitation[1]);
    if (!token || token.length > 512) throw new BridgeError(400, "邀请令牌无效");
    const input = await readJSON(request);
    sendJSON(response, 200, await fetchJSON(`${controlURL}/api/invitations/${encodeURIComponent(token)}/accept`, {
      method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(input),
    }));
    return;
  }

  throw new BridgeError(404, "接口不存在");
}

async function handleBridge(request, response, requestURL) {
  const pathname = requestURL.pathname;
  if (!bridgeEnabled) throw new BridgeError(404, "开发桥接未启用");
  if (requestURL.searchParams.has("role")) throw new BridgeError(400, "客户端角色参数已禁用");
  if (!sameOrigin(request)) throw new BridgeError(403, "来源校验失败");
  const session = await requireSession(request);
  requireCSRF(request, session);

  if (pathname === "/dev/status" && request.method === "GET") {
    const checks = await Promise.allSettled([fetchJSON(`${gatewayURL}/healthz`), fetchJSON(`${controlURL}/healthz`)]);
    sendJSON(response, 200, {
      mode: "mock-live",
      gateway: checks[0].status === "fulfilled" ? "online" : "offline",
      control: checks[1].status === "fulfilled" ? "online" : "offline",
      relay_key_ready: Boolean(relayState(session).secret),
    });
    return;
  }

  if (pathname.startsWith("/dev/admin/") && request.method === "GET") {
    const resource = pathname.slice("/dev/admin/".length);
    const upstreamPath = adminResources.get(resource);
    if (!upstreamPath) throw new BridgeError(404, "管理资源不存在");
    const payload = await controlRequest(session, upstreamPath);
    sendJSON(response, 200, { source: "live", resource, role: session.identity.role, identity: session.identity, tenant_id: payload.tenant_id, data: Array.isArray(payload.data) ? payload.data : [] });
    return;
  }

  if ((pathname === "/api/tenants" || pathname.startsWith("/api/tenants/")) && ["GET", "POST", "PATCH", "DELETE"].includes(request.method)) {
    const init = { method: request.method };
    if (!["GET", "HEAD"].includes(request.method)) init.body = JSON.stringify(await readJSON(request));
    sendJSON(response, request.method === "POST" ? 201 : 200, await controlRequest(session, `${pathname}${requestURL.search}`, init));
    return;
  }

  if (pathname === "/api/catalog" && request.method === "GET") {
    sendJSON(response, 200, await controlRequest(session, "/api/catalog"));
    return;
  }
  assertModelAccess(session);
  if (pathname === "/api/connections" && request.method === "GET") {
    sendJSON(response, 200, await controlRequest(session, "/api/passport/connections"));
    return;
  }

  if (pathname === "/api/policies/evaluate" && request.method === "POST") {
    const input = await readJSON(request);
    sendJSON(response, 200, await evaluatePolicy(session, String(input.scenario || "chat")));
    return;
  }

  if (pathname === "/api/copilot/chat" && request.method === "POST") {
    const input = await readJSON(request);
    sendJSON(response, 200, await copilotReply(session, input));
    return;
  }

  if (pathname.startsWith("/api/copilot/proposals/") && pathname.endsWith("/confirm") && request.method === "POST") {
    const proposalID = pathname.slice("/api/copilot/proposals/".length, -"/confirm".length);
    if (!proposalID.startsWith("proposal_") || proposalID.length > 80) throw new BridgeError(400, "提案 ID 无效");
    await auditCopilot(session, "propose_policy_change", "proposal_confirmed_noop");
    sendJSON(response, 202, { confirmed: true, executed: false, reason: "Release 0 proposal-only boundary" });
    return;
  }
  if ((pathname === "/dev/connections" || pathname === "/api/connections") && request.method === "POST") {
    const input = await readJSON(request);
    if (input.provider_id !== "mock-free" || !String(input.name || "").trim() || !String(input.credential || "").trim()) throw new BridgeError(400, "本地闭环需要完整的 Mock 连接信息");
    const created = await controlRequest(session, "/api/passport/connections", {
      method: "POST",
      body: JSON.stringify({ provider_id: "mock-free", name: String(input.name).trim(), credential: String(input.credential), authorization_scope: "member_owned", pooling_allowed: false }),
    });
    const verified = await controlRequest(session, `/api/passport/connections/${created.id}/verify`, { method: "POST", body: "{}" });
    sendJSON(response, 201, { id: verified.id, provider_id: verified.provider_id, name: verified.name, status: verified.status, authorization_scope: verified.authorization_scope, credential_fingerprint: verified.credential_fingerprint });
    return;
  }

  if (pathname === "/dev/relay-keys" && request.method === "POST") {
    const key = identityKey(session.identity);
    if (relayState(session).secret) throw new BridgeError(409, "已有本次会话 Relay Key，请先撤销");
    const created = await controlRequest(session, "/api/relay-keys", { method: "POST", body: JSON.stringify({ name: "web-release-zero" }) });
    relayStates.set(key, { secret: created.secret, id: created.relay_key.id });
    sendJSON(response, 201, { secret: created.secret, relay_key: { id: created.relay_key.id, prefix: created.relay_key.prefix, last_four: created.relay_key.last_four, fingerprint: created.relay_key.fingerprint }, display_once: true });
    return;
  }

  if (pathname === "/dev/relay-keys/current" && request.method === "DELETE") {
    await revokeRelayKey(session);
    response.writeHead(204, { "cache-control": "no-store" });
    response.end();
    return;
  }

  if (pathname === "/dev/smoke" && request.method === "POST") {
    const currentRelay = relayState(session);
    if (!currentRelay.secret) throw new BridgeError(409, "请先生成 Relay Key");
    const input = await readJSON(request);
    const target = protocolRequest(input.protocol, currentRelay.secret);
    let result;
    try {
      result = await fetchJSON(`${gatewayURL}${target.path}`, { method: "POST", headers: { "content-type": "application/json", ...target.headers }, body: JSON.stringify(target.body) });
    } catch (error) {
      if (error instanceof BridgeError && error.status === 401) {
        try { await revokeRelayKey(session); } catch { relayStates.delete(identityKey(session.identity)); }
        throw new BridgeError(410, "Relay Key 已失效并清理，请重新生成");
      }
      throw error;
    }
    const receipt = await controlRequest(session, `/api/receipts/${result.id}`);
    sendJSON(response, 200, { request_id: result.id, protocol: input.protocol, status: receipt.status, provider_id: receipt.provider_id || receipt.route?.provider_id || "mock-free", model: result.model || receipt.route?.model || "smart-auto", cost_microunits: receipt.cost_microunits, usage: receipt.usage });
    return;
  }

  if ((pathname === "/dev/receipts" || pathname === "/api/receipts") && request.method === "GET") {
    sendJSON(response, 200, await controlRequest(session, "/api/receipts"));
    return;
  }
  throw new BridgeError(404, "接口不存在");
}

createServer(async (request, response) => {
  const requestURL = new URL(request.url || "/", "http://localhost");
  const pathname = requestURL.pathname;
  try {
    if (pathname.startsWith("/auth/")) return await handleAuth(request, response, requestURL);
    if (pathname.startsWith("/dev/") || pathname.startsWith("/api/")) return await handleBridge(request, response, requestURL);
    const requested = pathname === "/" ? "/index.html" : pathname;
    const file = normalize(join(root, requested));
    if (!file.startsWith(root)) { response.writeHead(403).end(); return; }
    await stat(file);
    response.writeHead(200, { "content-type": mime[extname(file)] || "application/octet-stream", "cache-control": "no-store" });
    response.end(await readFile(file));
  } catch (error) {
    if (error instanceof BridgeError) return sendJSON(response, error.status, { error: { message: error.message } });
    if (pathname.startsWith("/dev/") || pathname.startsWith("/api/") || pathname.startsWith("/auth/")) return sendJSON(response, 503, { error: { message: "认证或开发闭环暂不可用" } });
    response.writeHead(404).end("not found");
  }
}).listen(port, "0.0.0.0", () => console.log(`web listening on ${port}; dev_bridge=${bridgeEnabled}; auth_users=${authUsers.length}`));
