import { spawn } from "node:child_process";
import { createServer } from "node:http";
import { randomBytes } from "node:crypto";
import { hashPassword } from "./auth.mjs";

const password = process.env.PASSPORT_VISUAL_PASSWORD;
if (!password) throw new Error("PASSPORT_VISUAL_PASSWORD is required");
const webPort = Number(process.env.PASSPORT_VISUAL_PORT || 13001);
const internalToken = randomBytes(24).toString("hex");
const sessions = new Map();

function send(response, status, value) {
  response.writeHead(status, { "content-type": "application/json" });
  response.end(JSON.stringify(value));
}

async function readBody(request) {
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

const catalog = [
  ["mock-free", "free-quick", "快速文本", ["text"], ["text"], "tokens", "measured", "mock"],
  ["mock-free", "free-mid", "均衡文本", ["text"], ["text"], "tokens", "measured", "mock"],
  ["mock-free", "free-brain", "推理文本", ["text"], ["text"], "tokens", "measured", "mock"],
  ["mock-free", "smart-auto", "智能自动路由", ["text"], ["text"], "tokens", "measured", "mock"],
  ["mock-free", "free-vision", "视觉理解", ["text", "image"], ["text"], "tokens", "measured", "mock"],
  ["unassigned", "free-image", "图像生成", ["text", "image"], ["image"], "images", "unknown", "unavailable"],
  ["unassigned", "free-tts", "语音合成", ["text"], ["audio"], "characters", "unknown", "unavailable"],
  ["mock-free", "free-asr", "语音识别", ["audio"], ["text"], "seconds", "measured", "mock"],
  ["mock-free", "free-embed", "文本向量", ["text"], ["embedding"], "tokens", "measured", "mock"],
  ["unassigned", "free-rerank", "结果重排", ["text"], ["ranking"], "requests", "unknown", "unavailable"],
].map(([provider_id, model_id, display_name, input_modalities, output_modalities, dimension, quota_type, availability]) => ({
  provider_id, model_id, display_name, input_modalities, output_modalities, dimension, quota_type, availability,
  context_window: dimension === "tokens" ? 32768 : 0, max_output: dimension === "tokens" ? 4096 : 0,
  tool_calling: ["free-quick", "free-mid", "free-brain", "smart-auto"].includes(model_id),
  json_schema_strict: false, streaming: ["free-quick", "free-mid", "free-brain", "smart-auto"].includes(model_id),
  lifecycle: availability === "unavailable" ? "paused" : "candidate", training_data_use: availability === "unavailable" ? "unknown" : "no",
  commercial_scope: availability === "unavailable" ? "unknown" : "local_test_only", pooling_allowed: false,
}));

const receipt = {
  request_id: "req_visual_01", status: "succeeded", model_alias: "smart-auto", selected_provider: "mock-free",
  attempts: [{ provider_id: "mock-free", status: "succeeded" }], usage: { input_tokens: 640, output_tokens: 180 },
  rate_limit: { status: "not_reported" }, cache: { status: "miss", read_tokens: 0 }, cost_microunits: 0,
  counterfactual_paid_cost: { status: "calculated", currency: "CNY", microunits: 2000, pricing_version: "visual-fixture" },
};

const control = createServer(async (request, response) => {
  const url = new URL(request.url || "/", "http://localhost");
  if (url.pathname === "/healthz") return send(response, 200, { status: "ok" });
  if (url.pathname === "/internal/v1/browser-sessions" && request.method === "POST") {
    if (request.headers["x-internal-service-token"] !== internalToken) return send(response, 401, { error: { message: "Unauthorized" } });
    const actor = await readBody(request);
    const token = `visual-session-${sessions.size + 1}`;
    sessions.set(token, actor);
    return send(response, 201, { token, identity: { ...actor, auth_kind: "session" } });
  }
  const actor = sessions.get(String(request.headers.authorization || "").replace("Bearer ", ""));
  if (!actor) return send(response, 401, { error: { message: "Unauthorized" } });
  if (url.pathname === "/api/catalog") return send(response, 200, { source: "runtime_catalog", data: catalog });
  if (url.pathname === "/api/passport/connections") return send(response, 200, { data: [{ id: "conn_visual", name: "本地闭环连接", provider_id: "mock-free", authorization_scope: "member_owned", status: "active" }] });
  if (url.pathname === "/api/receipts") return send(response, 200, { data: [receipt] });
  if (url.pathname === "/api/audit-events" && request.method === "POST") return send(response, 201, { recorded: true });
  if (url.pathname.startsWith("/api/admin/")) return send(response, 200, { tenant_id: actor.tenant_id, data: [] });
  return send(response, 200, { data: [] });
});

const gateway = createServer(async (request, response) => {
  const url = new URL(request.url || "/", "http://localhost");
  if (url.pathname === "/healthz") return send(response, 200, { status: "ok" });
  if (url.pathname === "/v1/responses") return send(response, 200, { id: "req_visual_copilot", output_text: "我会先检查目录和免费策略，再给出可核验的下一步。" });
  return send(response, 404, { error: { message: "Not found" } });
});

const policy = createServer(async (request, response) => {
  const url = new URL(request.url || "/", "http://localhost");
  if (url.pathname !== "/internal/v1/routes/evaluate") return send(response, 404, { error: { message: "Not found" } });
  const input = await readBody(request);
  return send(response, 200, {
    request_id: input.request?.request_id || "req_visual_route",
    selected: { id: "conn_visual", provider_id: "mock-free", model: "mock-free-chat" },
    evaluations: [
      { candidate: { id: "conn_visual", provider_id: "mock-free", model: "mock-free-chat", latency_ms: 15, quota: { dimension: "tokens", remaining: 1000000, reserved: 0, confidence: "measured" }, training_data_use: "no", cost_mode: "guaranteed_free" }, eligible: true, score: { total: 9320, quality: 1600, capacity: 2200, health: 2000, latency: 1800, context: 900, stability: 820 } },
      { candidate: { id: "paid_visual", provider_id: "paid-baseline", model: "paid-model", latency_ms: 8, training_data_use: "unknown", cost_mode: "paid" }, eligible: false, rejections: [{ code: "paid_cost_forbidden", message: "candidate can charge for this request" }], score: { total: 0 } },
    ],
    fallback_chain: ["conn_visual"], error: null,
  });
});

process.env.PASSPORT_WEB_SESSION_BACKEND = "memory";
process.env.PASSPORT_WEB_ALLOW_MEMORY_SESSIONS = "true";
const controlPort = await listen(control);
const gatewayPort = await listen(gateway);
const policyPort = await listen(policy);
const authUsers = [{ email: "owner@visual.test", user_id: "owner-visual", role: "owner", display_name: "产品 Owner", tenant_id: "tenant-visual", password_hash: hashPassword(password) }];
const web = spawn(process.execPath, ["scripts/server.mjs"], {
  cwd: process.cwd(),
  env: { ...process.env, PORT: String(webPort), PASSPORT_ENV: "development", PASSPORT_WEB_DEV_BRIDGE_ENABLED: "true", PASSPORT_WEB_SESSION_TTL_SECONDS: "28800", PASSPORT_WEB_AUTH_USERS_B64: Buffer.from(JSON.stringify(authUsers)).toString("base64"), TP_INTERNAL_SERVICE_TOKEN: internalToken, PASSPORT_CONTROL_URL: `http://127.0.0.1:${controlPort}`, PASSPORT_GATEWAY_URL: `http://127.0.0.1:${gatewayPort}`, PASSPORT_POLICY_URL: `http://127.0.0.1:${policyPort}` },
  stdio: ["ignore", "inherit", "inherit"],
});

console.log(`Visual preview: http://127.0.0.1:${webPort} (owner@visual.test)`);
const shutdown = () => {
  web.kill();
  control.close();
  gateway.close();
  policy.close();
  process.exit(0);
};
process.on("SIGINT", shutdown);
process.on("SIGTERM", shutdown);
await new Promise(() => {});
