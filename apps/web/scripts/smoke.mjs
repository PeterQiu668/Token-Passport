import { readFile } from "node:fs/promises";
import { execFileSync } from "node:child_process";
import "./build.mjs";

const [html, main, client, css, mobileCss, serverEntry, secureServer, authHelpers, dockerfile] = await Promise.all([
  readFile("dist/index.html", "utf8"),
  readFile("dist/main.js", "utf8"),
  readFile("dist/client.js", "utf8"),
  readFile("dist/styles.css", "utf8"),
  readFile("dist/mobile-fixes.css", "utf8"),
  readFile("scripts/server.mjs", "utf8"),
  readFile("scripts/secure-server.mjs", "utf8"),
  readFile("scripts/auth.mjs", "utf8"),
  readFile("Dockerfile", "utf8"),
]);
const browser = main + client;
const server = serverEntry + secureServer + authHelpers;
for (const runtimeFile of ["server.mjs", "secure-server.mjs", "auth.mjs"]) {
  if (!dockerfile.includes(`COPY scripts/${runtimeFile} ./scripts/${runtimeFile}`)) throw new Error(`Web runtime image is missing ${runtimeFile}`);
}

const views = ["总览", "算力接入", "场景选型", "接口网关", "智能路由", "API测试台", "调用回执", "钱包账单", "团队成员", "租户与席位", "渠道/Registry", "运行与容量", "安全中心", "算力猎手", "发布与合规"];
for (const view of views) if (!main.includes(`"${view}"`)) throw new Error(`Missing Release 0 view: ${view}`);

for (const value of ["已避免的付费成本", "暂无可复核金额", "模型能力目录", "Fallback Chain", "Agent 只提案，不上线", "钱包、充值与平台池均无执行路径", "不伪造 live 成功", "Relay Key 仅显示这一次"]) {
  if (!main.includes(value)) throw new Error(`Missing parity contract: ${value}`);
}
for (const removed of ["已复核候选（样本）", "1.42M tokens", "96 次 / 18s", "paid-baseline", "deepseek-r1"]) {
  if (main.includes(removed)) throw new Error(`Static demo state remains executable: ${removed}`);
}
if (main.includes("const providers = [") || main.includes("copilotProviders")) throw new Error("Hard-coded provider list remains in browser entrypoint");

for (const endpoint of ["/api/catalog", "/api/connections", "/api/policies/evaluate", "/api/receipts", "/api/copilot/chat", "/api/copilot/proposals/"]) {
  if (!client.includes(endpoint) && !server.includes(endpoint)) throw new Error(`Missing authenticated API: ${endpoint}`);
}
for (const scenario of ["chat", "code", "longform", "vision", "image", "asr", "embedding", "rerank"]) {
  if (!main.includes(`id: "${scenario}"`)) throw new Error(`Missing scenario: ${scenario}`);
}
for (const protocol of ["responses", "chat", "messages"]) if (!main.includes(`value="${protocol}"`)) throw new Error(`Missing protocol option: ${protocol}`);

for (const value of ["Copilot 平台助手", "对话式配置与路由解释", "问平台助手", "人工确认提案", "六步入门检查", "不要输入密码、Cookie、验证码或 API Key"]) {
  if (!main.includes(value)) throw new Error(`Missing conversational Copilot contract: ${value}`);
}
if (!main.includes('textarea id="copilotInput"') || !server.includes('model: "smart-auto"')) throw new Error("Copilot text input or smart-auto route missing");
if (!server.includes("read_catalog") || !server.includes("guide_connection") || !server.includes("propose_policy_change")) throw new Error("Copilot read/guide/propose tool classes missing");
if (!server.includes("auditCopilot") || server.includes('body: JSON.stringify({ prompt:')) throw new Error("Sanitized Copilot audit contract missing");

for (const role of ["owner", "admin", "member", "platform_ops"]) {
  if (!main.includes(`${role}:`) || !server.includes(`"${role}"`)) throw new Error(`Missing four-role integration: ${role}`);
}
for (const removedRole of ["auditor", "security_admin"]) {
  if (main.includes(`"${removedRole}"`) || server.includes(`"${removedRole}"`)) throw new Error(`Legacy role remains executable: ${removedRole}`);
}
for (const status of ["live", "mock", "forbidden", "error"]) {
  if (!main.includes(`${status}: "${status}"`)) throw new Error(`Missing explicit source state: ${status}`);
}
if (!main.includes("/dev/admin/") || main.includes("?role=") || !server.includes("/auth/login") || !server.includes("x-csrf-token") || !server.includes('searchParams.has("role")')) throw new Error("Authenticated bridge contract missing");
if (!main.includes("403 Forbidden") || !main.includes("未用静态样本补位")) throw new Error("Forbidden/error evidence boundary missing");

for (const token of ["createWalletTopup", "enablePlatformPool", "/wallet/topup", "/platform-pool", "/payments", "/billing/charge"]) {
  if (browser.includes(token)) throw new Error(`Forbidden financial execution path: ${token}`);
}
if (client.includes("./mock") || client.includes("providerFixtures")) throw new Error("Production API client imports mock fixtures");
if (!html.includes("main.js") || css.length < 6000) throw new Error("Build output is incomplete");
if (!css.includes("@media(max-width:720px)") || !css.includes("overflow-x:auto")) throw new Error("Mobile scan navigation contract missing");
if (!css.includes(".shell.copilot-expanded") || !css.includes(".copilot-chat") || !css.includes(".scenario-layout")) throw new Error("Responsive scenario/Copilot shell missing");
if (!html.includes("mobile-fixes.css") || !mobileCss.includes("scrollbar-width: none")) throw new Error("Mobile polish overrides missing");
execFileSync(process.execPath, ["--check", "dist/main.js"], { stdio: "inherit" });
execFileSync(process.execPath, ["--check", "dist/client.js"], { stdio: "inherit" });
console.log("Web smoke passed: 15 views, server catalog, policy explanations, empty states, receipts, and conversational Copilot.");