import { spawn } from "node:child_process";
import { createServer } from "node:http";
import { hashPassword } from "./auth.mjs";

const internalToken = "bridge-internal-token";
const controlSessions = new Map();
const issuedActors = [];
let relayCreates = 0;
let relayRevokes = 0;
let rejectNextRelay = true;
let copilotAuditEvents = 0;

function json(response, status, value) {
  response.writeHead(status, { "content-type": "application/json" });
  response.end(JSON.stringify(value));
}

async function body(request) {
  const chunks = [];
  for await (const chunk of request) chunks.push(chunk);
  return chunks.length ? JSON.parse(Buffer.concat(chunks).toString("utf8")) : {};
}

function listen(server) {
  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => resolve(server.address().port));
  });
}

async function availablePort() {
  const server = createServer();
  const port = await listen(server);
  await new Promise((resolve) => server.close(resolve));
  return port;
}

const control = createServer(async (request, response) => {
  const url = new URL(request.url || "/", "http://localhost");
  if (url.pathname === "/healthz") return json(response, 200, { status: "ok" });
  if (url.pathname === "/internal/v1/browser-sessions" && request.method === "POST") {
    if (request.headers["x-internal-service-token"] !== internalToken) return json(response, 401, { error: { message: "Unauthorized" } });
    const actor = await body(request);
    const token = `session-${issuedActors.length + 1}`;
    const identity = { tenant_id: actor.tenant_id, user_id: actor.user_id, role: actor.role, auth_kind: "session" };
    controlSessions.set(token, identity);
    issuedActors.push(identity);
    return json(response, 201, { token, identity });
  }
  const identity = controlSessions.get(String(request.headers.authorization || "").replace("Bearer ", ""));
  if (!identity) return json(response, 401, { error: { message: "Unauthorized" } });
  if (url.pathname === "/api/catalog" && request.method === "GET") return json(response, 200, { source: "runtime_catalog", data: [{ provider_id: "mock-free", model_id: "smart-auto", display_name: "智能自动路由", input_modalities: ["text"], output_modalities: ["text"], dimension: "tokens", quota_type: "measured", lifecycle: "candidate", training_data_use: "no", commercial_scope: "local_test_only", pooling_allowed: false, availability: "mock" }] });
  if (url.pathname === "/api/passport/connections" && request.method === "GET") return json(response, 200, { data: [] });
  if (url.pathname === "/api/receipts" && request.method === "GET") return json(response, 200, { data: [] });
  if (url.pathname === "/api/audit-events" && request.method === "POST") {
    const event = await body(request);
    if (!String(event.type || "").startsWith("copilot.") || event.prompt || event.cookie || event.credential) return json(response, 400, { error: { message: "Unsafe audit" } });
    copilotAuditEvents += 1;
    return json(response, 201, { recorded: true });
  }  if (url.pathname === "/api/relay-keys" && request.method === "POST") {
    if (identity.role === "platform_ops") return json(response, 403, { error: { message: "Forbidden" } });
    relayCreates += 1;
    return json(response, 201, { secret: `test-relay-${relayCreates}`, relay_key: { id: `relay-${relayCreates}`, prefix: "test", last_four: "0001", fingerprint: `fingerprint-${relayCreates}` } });
  }
  if (url.pathname.startsWith("/api/relay-keys/") && request.method === "DELETE") {
    relayRevokes += 1;
    response.writeHead(204);
    return response.end();
  }
  if (url.pathname === "/api/receipts/req-bridge-recovery") return json(response, 200, { request_id: "req-bridge-recovery", status: "succeeded", provider_id: "mock-free", cost_microunits: 0, usage: { total_tokens: 3 } });
  if (url.pathname === "/api/admin/tenants") {
    if (identity.role === "member") return json(response, 403, { error: { message: "Forbidden" } });
    return json(response, 200, { tenant_id: identity.tenant_id, data: [{ id: identity.tenant_id, name: "Smoke Team", mode: "private_team", user_count: 4, connection_count: 1, receipt_count: 0 }] });
  }
  if (url.pathname === "/api/admin/security/events") {
    if (identity.role !== "platform_ops" && identity.role !== "owner" && identity.role !== "admin") return json(response, 403, { error: { message: "Forbidden" } });
    return json(response, 200, { tenant_id: identity.tenant_id, data: [{ id: "evt-smoke", type: "session.created", severity: "info", actor_role: identity.role, resource_type: "session", resource_id: "redacted" }] });
  }
  return json(response, 200, { tenant_id: identity.tenant_id, data: [] });
});

const gateway = createServer((request, response) => {
  const url = new URL(request.url || "/", "http://localhost");
  if (url.pathname === "/healthz") return json(response, 200, { status: "ok" });
  if (url.pathname === "/v1/responses" && rejectNextRelay) {
    rejectNextRelay = false;
    return json(response, 401, { error: { message: "Unauthorized" } });
  }
  if (url.pathname === "/v1/responses") return json(response, 200, { id: "req-bridge-recovery", model: "smart-auto" });
  return json(response, 404, { error: { message: "Not found" } });
});

const policy = createServer(async (request, response) => {
  const url = new URL(request.url || "/", "http://localhost");
  if (url.pathname !== "/internal/v1/routes/evaluate" || request.headers["x-internal-service-token"] !== internalToken) return json(response, 404, { error: { message: "Not found" } });
  const input = await body(request);
  const requestID = input.request?.request_id || "req-policy-smoke";
  return json(response, 200, {
    request_id: requestID,
    selected: { id: "candidate-smoke", provider_id: "mock-free", model: "mock-free-chat" },
    evaluations: [{ candidate: { id: "candidate-smoke", provider_id: "mock-free", model: "mock-free-chat", latency_ms: 12, quota: { dimension: "tokens", remaining: 1000, reserved: 0, confidence: "measured" }, training_data_use: "no", cost_mode: "guaranteed_free" }, eligible: true, score: { total: 9200 } }],
    fallback_chain: ["candidate-smoke"],
    error: null,
  });
});
const password = "correct-horse-battery-staple";
const users = [
  ["owner@example.test", "owner-user", "owner", "Owner"],
  ["member@example.test", "member-user", "member", "Member"],
  ["member2@example.test", "member-user-2", "member", "Member Two"],
  ["ops@example.test", "ops-user", "platform_ops", "Platform Ops"],
].map(([email, user_id, role, display_name]) => ({ email, user_id, role, display_name, tenant_id: "tenant-smoke", password_hash: hashPassword(password) }));

const controlPort = await listen(control);
const gatewayPort = await listen(gateway);
const policyPort = await listen(policy);
const webPort = await availablePort();
const web = spawn(process.execPath, ["scripts/server.mjs"], {
  cwd: process.cwd(),
  env: {
    ...process.env,
    PORT: String(webPort),
    PASSPORT_ENV: "development",
    PASSPORT_WEB_DEV_BRIDGE_ENABLED: "true",
    PASSPORT_WEB_SESSION_BACKEND: "memory",
    PASSPORT_WEB_ALLOW_MEMORY_SESSIONS: "true",
    PASSPORT_WEB_SESSION_TTL_SECONDS: "2",
    PASSPORT_WEB_AUTH_USERS_B64: Buffer.from(JSON.stringify(users)).toString("base64"),
    TP_INTERNAL_SERVICE_TOKEN: internalToken,
    PASSPORT_CONTROL_URL: `http://127.0.0.1:${controlPort}`,
    PASSPORT_GATEWAY_URL: `http://127.0.0.1:${gatewayPort}`,
    PASSPORT_POLICY_URL: `http://127.0.0.1:${policyPort}`,
  },
  stdio: ["ignore", "pipe", "pipe"],
});

async function request(path, expected, init = {}, auth = null) {
  const headers = { ...(init.headers || {}) };
  if (auth?.cookie) headers.cookie = auth.cookie;
  if (auth?.csrf && !["GET", "HEAD"].includes(String(init.method || "GET").toUpperCase())) headers["x-csrf-token"] = auth.csrf;
  const response = await fetch(`http://127.0.0.1:${webPort}${path}`, { ...init, headers, signal: AbortSignal.timeout(4_000) });
  const value = response.status === 204 ? null : await response.json();
  if (response.status !== expected) throw new Error(`${path}: status=${response.status} body=${JSON.stringify(value)}`);
  return { value, response };
}

async function login(email) {
  const { value, response } = await request("/auth/login", 200, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ email, password }),
  });
  return { cookie: response.headers.get("set-cookie").split(";", 1)[0], csrf: value.csrf_token, identity: value.identity };
}

try {
  let ready = false;
  for (let attempt = 0; attempt < 50; attempt += 1) {
    try {
      await request("/auth/session", 200);
      ready = true;
      break;
    } catch {
      await new Promise((resolve) => setTimeout(resolve, 50));
    }
  }
  if (!ready) throw new Error("Secure Web bridge did not start");

  const staticPage = await fetch(`http://127.0.0.1:${webPort}/`);
  if (staticPage.status !== 200 || !(await staticPage.text()).includes('<div id="app"></div>')) throw new Error("Static index route failed");
  const staticClient = await fetch(`http://127.0.0.1:${webPort}/client.js`);
  if (staticClient.status !== 200 || !(await staticClient.text()).includes("createApiClient")) throw new Error("Static client module route failed");

  await request("/dev/status", 401);
  await request("/auth/login", 401, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ email: "owner@example.test", password: "wrong-password" }) });

  const owner = await login("owner@example.test");
  const session = await request("/auth/session", 200, {}, owner);
  if (!session.value.authenticated || session.value.identity.role !== "owner" || session.value.csrf_token !== owner.csrf) throw new Error("Owner session recovery failed");
  const catalog = await request("/api/catalog", 200, {}, owner);
  if (catalog.value.data[0]?.model_id !== "smart-auto") throw new Error("Catalog bridge mismatch");
  const policyResult = await request("/api/policies/evaluate", 200, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ scenario: "chat" }) }, owner);
  if (policyResult.value.source !== "policy_engine" || policyResult.value.selected?.provider_id !== "mock-free") throw new Error("Policy explanation mismatch");
  const copilot = await request("/api/copilot/chat", 200, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ message: "请介绍模型目录", scenario: "chat" }) }, owner);
  if (copilot.value.tool !== "read_catalog" || copilot.value.action?.view !== "scenarios") throw new Error("Copilot read tool mismatch");
  const proposal = await request("/api/copilot/chat", 200, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ message: "请启用付费策略", scenario: "chat" }) }, owner);
  if (!proposal.value.proposal?.requires_confirmation || proposal.value.proposal.executable) throw new Error("Copilot proposal boundary mismatch");
  const confirmed = await request(`/api/copilot/proposals/${proposal.value.proposal.id}/confirm`, 202, { method: "POST", headers: { "content-type": "application/json" }, body: "{}" }, owner);
  if (confirmed.value.executed !== false) throw new Error("Proposal unexpectedly executed");  const admin = await request("/dev/admin/tenants", 200, {}, owner);
  if (admin.value.source !== "live" || admin.value.role !== "owner" || admin.value.identity.user_id !== "owner-user") throw new Error("Server-side owner identity mismatch");
  await request("/dev/admin/tenants?role=platform_ops", 400, {}, owner);
  await request("/dev/relay-keys", 403, { method: "POST", headers: { "content-type": "application/json" }, body: "{}" }, { cookie: owner.cookie, csrf: "wrong-csrf" });
  await request("/dev/relay-keys", 403, { method: "POST", headers: { "content-type": "application/json" }, body: "{}" }, { cookie: owner.cookie });
  await request("/dev/relay-keys", 201, { method: "POST", headers: { "content-type": "application/json" }, body: "{}" }, owner);
  const stale = await request("/dev/smoke", 410, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ protocol: "responses" }) }, owner);
  if (stale.value.error?.message !== "Relay Key 已失效并清理，请重新生成") throw new Error("Stale Relay Key message mismatch");
  await request("/dev/relay-keys", 201, { method: "POST", headers: { "content-type": "application/json" }, body: "{}" }, owner);
  const recovered = await request("/dev/smoke", 200, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ protocol: "responses" }) }, owner);
  if (recovered.value.status !== "succeeded" || recovered.value.cost_microunits !== 0) throw new Error("Relay recovery smoke mismatch");

  const member = await login("member@example.test");
  await request("/dev/admin/tenants", 403, {}, member);
  await request("/dev/admin/tenants?role=owner", 400, {}, member);
  const member2 = await login("member2@example.test");
  if (member.identity.user_id === member2.identity.user_id) throw new Error("Same-role invite users collapsed to one identity");

  const ops = await login("ops@example.test");
  const security = await request("/dev/admin/security", 200, {}, ops);
  if (security.value.data[0]?.actor_role !== "platform_ops") throw new Error("Platform Ops read-only merge failed");
  await request("/dev/relay-keys", 403, { method: "POST", headers: { "content-type": "application/json" }, body: "{}" }, ops);

  await new Promise((resolve) => setTimeout(resolve, 2_050));
  await request("/dev/status", 401, {}, ops);
  if (!issuedActors.some((actor) => actor.user_id === "member-user") || !issuedActors.some((actor) => actor.user_id === "member-user-2")) throw new Error("Control did not receive unique invite identities");
  if (relayCreates !== 2 || relayRevokes !== 1) throw new Error(`Relay lifecycle mismatch creates=${relayCreates} revokes=${relayRevokes}`);
  if (copilotAuditEvents < 3) throw new Error(`Copilot audit events missing: ${copilotAuditEvents}`);

  console.log("Secure bridge smoke passed: auth, catalog, policy explanation, conversational Copilot audit, proposal no-op, role/CSRF/expiry, Relay recovery.");
} finally {
  web.kill();
  await Promise.all([new Promise((resolve) => control.close(resolve)), new Promise((resolve) => gateway.close(resolve)), new Promise((resolve) => policy.close(resolve))]);
}
