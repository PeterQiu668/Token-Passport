import { createApiClient } from "./client.js";

const views = [
  ["overview", "总览", "▦", "user"],
  ["sources", "算力接入", "+", "user"],
  ["scenarios", "场景选型", "◎", "user"],
  ["gateway", "接口网关", "⇆", "user"],
  ["routing", "智能路由", "⇄", "user"],
  ["playground", "API测试台", "▶", "user"],
  ["receipts", "调用回执", "≡", "user"],
  ["wallet", "钱包账单", "¥", "user"],
  ["team", "团队成员", "☷", "user"],
  ["tenants", "租户与席位", "◎", "admin"],
  ["channels", "渠道/Registry", "◇", "admin"],
  ["operations", "运行与容量", "⌁", "admin"],
  ["security", "安全中心", "□", "admin"],
  ["scout", "算力猎手", "✦", "admin"],
  ["compliance", "发布与合规", "✓", "admin"],
];

const scenarioTasks = [
  { id: "chat", label: "日常对话", alias: "smart-auto", need: "text", description: "通用问答与客服" },
  { id: "code", label: "代码开发", alias: "free-mid", need: "tools", description: "代码解释与工具调用" },
  { id: "longform", label: "长文推理", alias: "free-brain", need: "text", description: "长上下文整理与推理" },
  { id: "vision", label: "视觉理解", alias: "free-vision", need: "image", description: "图片问答与内容识别" },
  { id: "image", label: "图像生成", alias: "free-image", need: "image-output", description: "文本或参考图生成" },
  { id: "asr", label: "语音识别", alias: "free-asr", need: "audio", description: "音频转文字" },
  { id: "embedding", label: "文本向量", alias: "free-embed", need: "embedding", description: "检索与相似度" },
  { id: "rerank", label: "结果重排", alias: "free-rerank", need: "ranking", description: "候选结果精排" },
];
const roleLabels = {
  owner: "Owner",
  admin: "Admin",
  member: "Member",
  platform_ops: "Platform Ops",
};

const roleViews = {
  owner: views.map(([id]) => id),
  admin: ["overview", "sources", "scenarios", "gateway", "routing", "playground", "receipts", "team", "tenants", "channels", "operations", "security", "compliance"],
  member: ["overview", "sources", "scenarios", "gateway", "routing", "playground", "receipts", "team"],
  platform_ops: ["tenants", "channels", "operations", "security", "scout", "compliance"],
};

const adminViewResources = {
  channels: ["providers", "channels"],
  operations: ["operations"],
  security: ["security"],
};

const state = {
  view: "overview",
  role: "",
  auth: { status: "checking", configured: true, identity: null, csrfToken: "", error: "" },
  bridge: { mode: "checking", gateway: "unknown", control: "unknown", relay_key_ready: false },
  modal: false,
  toast: "",
  relaySecret: "",
  relayMeta: null,
  protocol: "responses",
  smokeState: "idle",
  smokeResult: null,
  receipts: [],
  receiptsState: "idle",
  connectionResult: null,
  catalog: [],
  catalogState: "idle",
  catalogError: "",
  catalogFilter: "all",
  connections: [],
  connectionsState: "idle",
  selectedScenario: "chat",
  routeEvaluation: null,
  routeState: "idle",
  routeError: "",
  tenantUI: {
    tenants: { status: "idle", data: [], error: "" },
    members: { status: "idle", data: [], error: "", tenantId: "" },
    invitations: { status: "idle", data: [], error: "", tenantId: "" },
    selectedTenantId: "", dialog: null, busy: "", actionError: "", notice: "", invitationSecret: "",
  },
  copilotMessages: [{ role: "assistant", text: "你好，我是平台助手。你可以直接问我怎么选模型、接入 BYOK、解释路由或查看回执。" }],
  copilotAction: null,
  copilotProposal: null,
  admin: {},
  copilotOpen: !window.matchMedia("(max-width: 1280px)").matches,
  copilotBusy: "",
  copilotError: "",
};

const el = (id) => document.getElementById(id);
const badge = (text, tone = "green") => `<span class="badge ${tone}">${text}</span>`;
const panel = (title, body, action = "") => `<section class="panel"><header><h2>${title}</h2>${action}</header><div class="panel-body">${body}</div></section>`;
const escapeHTML = (value) => String(value ?? "").replace(/[&<>"']/g, (char) => ({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[char]));

function responseItems(payload, key) {
  if (Array.isArray(payload)) return payload;
  if (Array.isArray(payload?.data)) return payload.data;
  if (Array.isArray(payload?.[key])) return payload[key];
  return [];
}

function currentTenantId() {
  return state.tenantUI.selectedTenantId || state.auth.identity?.tenant_id || "";
}

function canManageMembers() {
  return state.role === "owner" || state.role === "admin";
}

function mfaState() {
  const identity = state.auth.identity || {};
  const privileged = ["owner", "admin", "platform_ops"].includes(state.role);
  const raw = identity.mfa_status || (identity.mfa_verified === true ? "verified" : identity.mfa_enrolled === false ? "not_enrolled" : "unknown");
  return { required: privileged || identity.mfa_required === true, verified: raw === "verified" || raw === "recent", status: raw };
}

function mfaLabel(value) {
  const labels = { verified: "MFA 已验证", recent: "MFA 已验证", enrolled: "MFA 已绑定", not_enrolled: "MFA 未绑定", required: "MFA 待验证", unknown: "MFA 状态待返回" };
  return labels[value] || labels.unknown;
}

function identityStatusBadge(value) {
  const tones = { active: "green", accepted: "green", pending: "blue", invited: "blue", disabled: "orange", revoked: "gray", expired: "gray", removed: "red" };
  return badge(escapeHTML(value || "unknown"), tones[value] || "gray");
}

function sensitiveActionsAllowed() {
  const mfa = mfaState();
  return !mfa.required || mfa.verified;
}

function requireSensitiveAccess() {
  if (sensitiveActionsAllowed()) return true;
  state.tenantUI.actionError = "当前角色必须完成 MFA 并由服务端返回已验证状态，才能执行敏感操作。";
  render();
  return false;
}

class APIError extends Error {
  constructor(status, message) {
    super(message);
    this.status = status;
  }
}

async function api(path, options = {}) {
  const method = String(options.method || "GET").toUpperCase();
  const headers = { "content-type": "application/json", ...(options.headers || {}) };
  if (!["GET", "HEAD", "OPTIONS"].includes(method) && state.auth.csrfToken) headers["x-csrf-token"] = state.auth.csrfToken;
  const response = await fetch(path, { ...options, headers });
  if (response.status === 204) return null;
  const payload = await response.json().catch(() => ({}));
  if (!response.ok) {
    if (response.status === 401 && !path.startsWith("/auth/")) {
      state.auth = { status: "anonymous", configured: true, identity: null, csrfToken: "", error: "会话已过期，请重新登录" };
      state.role = "";
      render();
    }
    throw new APIError(response.status, payload.error?.message || `请求失败 (${response.status})`);
  }
  return payload;
}

const client = createApiClient(api);

function notify(message) {
  state.toast = message;
  render();
  setTimeout(() => { state.toast = ""; render(); }, 2600);
}

function navigate(view) {
  state.view = view;
  render();
  void loadAdminView(view);
  void loadIdentityView(view);
}

function copilotOnboarding() {
  const online = state.bridge.gateway === "online" && state.bridge.control === "online";
  const checks = [
    ["服务可达", online],
    ["BYOK 连接", state.connections.length > 0],
    ["Relay Key", Boolean(state.bridge.relay_key_ready)],
    ["协议测试", state.smokeState === "success"],
    ["调用回执", state.receipts.length > 0],
    ["路由解释", Boolean(state.routeEvaluation)],
  ];
  return `<details class="onboarding-skill" ${state.connections.length === 0 ? "open" : ""}><summary>六步入门检查 · ${checks.filter((item) => item[1]).length}/6</summary><ol>${checks.map(([label, done]) => `<li class="${done ? "done" : ""}"><span>${done ? "✓" : "·"}</span>${label}</li>`).join("")}</ol></details>`;
}

function copilotConversation() {
  return state.copilotMessages.map((message) => `<article class="chat-message ${message.role}"><b>${message.role === "assistant" ? "Copilot" : "你"}</b><p>${escapeHTML(message.text)}</p></article>`).join("");
}

function copilotActionCard() {
  if (!state.copilotAction) return "";
  return `<button class="copilot-guide" data-copilot-view="${escapeHTML(state.copilotAction.view)}">${escapeHTML(state.copilotAction.label || "打开对应页面")}</button>`;
}

function copilotProposalCard() {
  const proposal = state.copilotProposal;
  if (!proposal) return "";
  return `<article class="copilot-proposal"><div><b>${escapeHTML(proposal.title)}</b>${badge(proposal.executable ? "可执行" : "仅提案", proposal.executable ? "green" : "orange")}</div><p>${escapeHTML(proposal.summary)}</p><button id="confirmCopilotProposal" ${state.copilotBusy ? "disabled" : ""}>${proposal.confirmed ? "已确认，未执行" : "人工确认提案"}</button></article>`;
}

function copilot() {
  return `<section class="copilot-panel" id="copilotPanel" aria-label="Copilot 平台助手">
    <header class="copilot-header"><div><span class="copilot-mark" aria-hidden="true">C</span><div><b>Copilot 平台助手</b><small>对话式配置与路由解释</small></div></div><button class="icon-button" id="closeCopilot" aria-label="收起 Copilot 平台助手" title="收起助手">×</button></header>
    <div class="copilot-body">
      <div class="copilot-context"><span>当前页面</span><b>${escapeHTML((views.find((item) => item[0] === state.view) || views[0])[1])}</b></div>
      ${copilotOnboarding()}
      <div class="copilot-chat" id="copilotMessages" aria-live="polite">${copilotConversation()}</div>
      <div id="copilotAction">${copilotActionCard()}</div>
      <div id="copilotProposal">${copilotProposalCard()}</div>
      ${state.copilotError ? `<div class="result error" role="alert">${escapeHTML(state.copilotError)}</div>` : ""}
      <form id="copilotForm" class="copilot-composer"><label for="copilotInput">问平台助手</label><textarea id="copilotInput" name="message" rows="3" maxlength="2000" placeholder="例如：为什么这次没有选中免费模型？" required></textarea><button class="primary" type="submit" ${state.copilotBusy ? "disabled" : ""}>${state.copilotBusy ? "处理中…" : "发送"}</button></form>
      <div class="copilot-boundary"><b>安全边界</b><span>不要输入密码、Cookie、验证码或 API Key。读取工具直接返回；引导工具只导航；变更工具只生成待确认提案。</span></div>
      <button class="copilot-locked" data-locked="钱包、平台池与转售">钱包 / 平台池 / 转售保持锁定</button>
    </div>
  </section>`;
}
function stat(label, value, note) {
  return `<article class="stat"><span>${label}</span><strong>${value}</strong><small>${note}</small></article>`;
}

function adminRecord(resource) {
  return state.admin[`${state.role}:${resource}`] || { status: "idle", data: [], message: "尚未读取管理 API" };
}

function sourceChip(status) {
  const labels = { live: "live", mock: "mock", forbidden: "forbidden", error: "error", loading: "loading", idle: "idle" };
  const tones = { live: "green", mock: "orange", forbidden: "red", error: "red", loading: "blue", idle: "gray" };
  return badge(labels[status] || "error", tones[status] || "red");
}

function adminPanel(resource, title, renderData) {
  const record = adminRecord(resource);
  const action = `<div class="admin-source">${sourceChip(record.status)}<button data-admin-refresh="${resource}" ${record.status === "loading" ? "disabled" : ""}>刷新</button></div>`;
  let body = "";
  if (record.status === "live" || record.status === "mock") {
    body = `${record.status === "mock" ? `<div class="boundary"><b>mock 数据。</b> 仅用于界面验证，不是 Control API 事实。</div>` : ""}${renderData(record.data, record)}`;
  } else if (record.status === "forbidden") {
    body = `<div class="result error"><b>403 Forbidden</b><span>角色 ${escapeHTML(state.role)} 无权读取 ${escapeHTML(resource)}。这是服务端 RBAC 的真实拒绝结果。</span></div>`;
  } else if (record.status === "error") {
    body = `<div class="result error"><b>管理 API 读取失败</b><span>${escapeHTML(record.message)}</span></div>`;
  } else {
    body = `<div class="empty">${record.status === "loading" ? "正在读取本地 Control API…" : "等待读取管理 API。"}</div>`;
  }
  return panel(title, body, action);
}

function counterfactualMicrounits(receipt) {
  const value = receipt.counterfactual_paid_cost;
  if (typeof value === "number") return value;
  if (value && typeof value === "object") return Number(value.microunits ?? value.amount_microunits ?? 0);
  return 0;
}

function overview() {
  const online = state.bridge.gateway === "online" && state.bridge.control === "online";
  const savings = state.receipts.reduce((sum, receipt) => sum + counterfactualMicrounits(receipt), 0);
  const verifiedSavings = savings > 0 ? `¥${(savings / 1_000_000).toFixed(4)}` : "暂无可复核金额";
  const receiptNote = state.receipts.length ? `来自 ${state.receipts.length} 条服务端回执` : "完成调用后由回执累计";
  const connectionValue = state.connectionsState === "success" ? String(state.connections.length) : "未读取";
  return `<div class="stats">
    ${stat("已避免的付费成本", verifiedSavings, receiptNote)}
    ${stat("本人 BYOK 连接", connectionValue, state.connections.length ? "仅本人或组织授权" : "尚未添加连接")}
    ${stat("真实调用回执", String(state.receipts.length), state.receipts.length ? "成功、失败和阻断均留证" : "暂无调用证据")}
    ${stat("开发闭环", online ? "在线" : "未验证", online ? "Gateway 与 Control 可达" : "不伪造 live 成功")}
  </div><div class="grid2">
    ${panel("开始使用", state.connections.length === 0 ? `<div class="empty-state"><b>还没有可用连接</b><p>添加本人或组织授权的 API Key，系统才会生成属于你的候选路线。</p><button data-view="sources">添加第一个 BYOK 连接</button></div>` : state.receipts.length === 0 ? `<div class="empty-state"><b>连接已就绪，尚无调用回执</b><p>前往测试台生成一次真实请求，随后可核对费用、回退链和路由原因。</p><button data-view="playground">运行第一次调用</button></div>` : `<div class="evidence-list"><div><span>最近回执</span><b>${escapeHTML(state.receipts[0]?.request_id || "-")}</b></div><div><span>最近状态</span><b>${escapeHTML(state.receipts[0]?.status || "-")}</b></div><div><span>反事实成本</span><b>${verifiedSavings}</b></div></div><button data-view="receipts">核对全部回执</button>`) }
    ${panel("Release 0 成本合同", `<dl><div><dt>最高层级</dt><dd>Tier 0 · 仅免费</dd></div><div><dt>单请求成本上限</dt><dd>¥0.00</dd></div><div><dt>凭证边界</dt><dd>本人 BYOK / 组织授权</dd></div><div><dt>额度快照</dt><dd>${state.connections.length ? "等待 Provider 实测" : "暂无数据"}</dd></div><div><dt>团队成员</dt><dd>${state.tenantUI.members.status === "success" ? state.tenantUI.members.data.length : "未读取"}</dd></div></dl><button class="wide locked" data-locked="付费层级">付费回退未启用</button><div class="boundary">个人订阅池化、批量注册、公共转售永久不在本版本范围内。</div>`)}</div>`;
}
function catalogMatches(item, filter) {
  if (filter === "all") return true;
  if (filter === "tools") return Boolean(item.tool_calling);
  if (filter === "image") return item.input_modalities?.includes("image") || item.output_modalities?.includes("image");
  if (filter === "audio") return item.input_modalities?.includes("audio") || item.output_modalities?.includes("audio");
  return item.input_modalities?.includes(filter) || item.output_modalities?.includes(filter);
}

function sources() {
  const filters = [["all", "全部"], ["text", "文本"], ["image", "图像"], ["audio", "音频"], ["embedding", "向量"], ["ranking", "重排"], ["tools", "工具调用"]];
  const items = state.catalog.filter((item) => catalogMatches(item, state.catalogFilter));
  const connections = state.connections.map((item) => `<article class="connection-row"><div><b>${escapeHTML(item.name || item.id)}</b><small>${escapeHTML(item.provider_id)} · ${escapeHTML(item.authorization_scope)}</small></div>${badge(item.status || "unknown", item.status === "active" ? "green" : "orange")}</article>`).join("");
  const catalog = items.map((item) => {
    const capability = [...(item.input_modalities || []).map((value) => `入:${value}`), ...(item.output_modalities || []).map((value) => `出:${value}`)];
    const tone = item.availability === "live" ? "green" : item.availability === "mock" ? "orange" : "gray";
    return `<article class="model-row"><div class="model-title"><span class="provider-logo">${escapeHTML(item.display_name?.slice(0, 1) || "M")}</span><div><b>${escapeHTML(item.display_name)}</b><code>${escapeHTML(item.model_id)}</code></div></div><div class="capability-tags">${capability.map((value) => `<span>${escapeHTML(value)}</span>`).join("")}${item.tool_calling ? `<span>tools</span>` : ""}${item.streaming ? `<span>stream</span>` : ""}</div><div class="model-meta"><span>${escapeHTML(item.dimension)} · ${escapeHTML(item.quota_type)}</span><span>${escapeHTML(item.training_data_use)} training · ${escapeHTML(item.commercial_scope)}</span></div>${badge(item.availability, tone)}</article>`;
  }).join("");
  const connectionEvidence = state.connectionResult ? `<div class="result success"><b>加密连接已验证</b><code>${escapeHTML(state.connectionResult.id)}</code><span>${escapeHTML(state.connectionResult.provider_id)} · ${escapeHTML(state.connectionResult.status)} · ${escapeHTML(state.connectionResult.credential_fingerprint)}</span></div>` : "";
  return `${panel("本人或组织授权的连接", `<div class="toolbar"><span class="note">${state.connectionsState === "loading" ? "正在读取连接…" : `服务端返回 ${state.connections.length} 个连接`}</span><button id="openConnection">+ 添加连接</button></div>${connectionEvidence}${connections || `<div class="empty-state"><b>暂无连接</b><p>目录候选不会自动成为你的可路由算力。</p><button id="emptyAddConnection">添加第一个连接</button></div>`}`)}
  ${panel("模型能力目录", `<div class="catalog-toolbar"><div class="filter-chips">${filters.map(([id, label]) => `<button class="filter-chip ${state.catalogFilter === id ? "active" : ""}" data-catalog-filter="${id}">${label}</button>`).join("")}</div><span>${sourceChip(state.catalogState === "success" ? "live" : state.catalogState === "error" ? "error" : "loading")}</span></div>${state.catalogState === "error" ? `<div class="result error">${escapeHTML(state.catalogError)}</div>` : catalog || `<div class="empty">${state.catalogState === "loading" ? "正在从 /api/catalog 读取…" : "当前筛选没有模型。"}</div>`}`)}
  <div class="boundary">目录中的 live/mock/unavailable 是运行证据标签。mock 只证明本地闭环；未知训练、商业范围或额度一律不能进入免费生产路由。</div>`;
}

function scenarios() {
  const selectedTask = scenarioTasks.find((item) => item.id === state.selectedScenario) || scenarioTasks[0];
  const model = state.catalog.find((item) => item.model_id === selectedTask.alias);
  const evaluation = state.routeEvaluation?.scenario === selectedTask.id ? state.routeEvaluation : null;
  const statusTone = model?.availability === "live" ? "green" : model?.availability === "mock" ? "orange" : "gray";
  return `<div class="scenario-layout"><section class="task-rail">${scenarioTasks.map((task) => `<button class="task-button ${task.id === selectedTask.id ? "active" : ""}" data-scenario="${task.id}"><b>${task.label}</b><span>${task.description}</span></button>`).join("")}</section><section class="scenario-result"><header><div><span>推荐标准别名</span><h2>${escapeHTML(model?.display_name || selectedTask.label)}</h2><code>${escapeHTML(selectedTask.alias)}</code></div>${badge(model?.availability || "unavailable", statusTone)}</header>${model ? `<div class="scenario-facts"><div><span>Provider</span><b>${escapeHTML(model.provider_id)}</b></div><div><span>额度形态</span><b>${escapeHTML(model.quota_type)}</b></div><div><span>计量维度</span><b>${escapeHTML(model.dimension)}</b></div><div><span>上下文</span><b>${model.context_window ? Number(model.context_window).toLocaleString() : "未声明"}</b></div><div><span>训练使用</span><b>${escapeHTML(model.training_data_use)}</b></div><div><span>商业范围</span><b>${escapeHTML(model.commercial_scope)}</b></div><div><span>延迟</span><b>${evaluation?.selected ? `${evaluation.candidates.find((item) => item.id === evaluation.selected.id)?.latency_ms ?? "未测"} ms` : "待策略评估"}</b></div><div><span>池化</span><b>${model.pooling_allowed ? "允许" : "禁止"}</b></div></div>` : `<div class="empty">目录未返回该别名，不能给出假推荐。</div>`}<button class="primary" id="evaluateScenario" ${state.routeState === "loading" ? "disabled" : ""}>${state.routeState === "loading" ? "评估中…" : "用策略引擎验证路线"}</button>${evaluation ? routeExplanation(evaluation) : `<div class="boundary">推荐来自 /api/catalog；实际是否可用必须经过策略硬过滤、额度与归属检查。</div>`}</section></div>`;
}
function gateway() {
  return `<div class="flow">${[
    ["1", "标准入口", "Responses / Chat / Messages"],
    ["2", "Canonical IR", "严格字段映射与能力校验"],
    ["3", "策略决策", "免费硬过滤与归属校验"],
    ["4", "精确渠道", "provider + model + connection"],
    ["5", "标准输出", "响应、错误与 SSE 事件"],
  ].map((item) => `<article><b>${item[0]} · ${item[1]}</b><span>${item[2]}</span></article>`).join("")}</div>
  <div class="grid2">${panel("北向兼容", `<div class="endpoint"><code>POST /v1/responses</code><span>OpenAI Responses</span></div><div class="endpoint"><code>POST /v1/chat/completions</code><span>Chat Completions</span></div><div class="endpoint"><code>POST /v1/messages</code><span>Anthropic Messages</span></div>`)}${panel("执行约束", `<ul class="checks"><li>strict：不能表达的字段直接阻断</li><li>路由后只执行签名决策中的精确渠道</li><li>适配器不得自行 fallback 到付费线路</li><li>首 token 后锁定路线</li></ul>`)}</div>`;
}

function reasonLabel(reason) {
  const labels = { capability_unsupported: "能力不匹配", capability_unknown: "能力未知", quota_missing: "缺少额度快照", quota_exhausted: "额度耗尽", paid_cost_forbidden: "付费候选被阻断", owner_mismatch: "不属于当前用户", pooling_forbidden: "禁止池化", training_use_forbidden: "训练用途不合规", rate_limited: "触发限流" };
  return labels[reason.code] || reason.message || reason.code;
}

function routeExplanation(evaluation) {
  const candidates = evaluation.candidates || [];
  const rows = candidates.map((item) => {
    const selected = evaluation.selected?.id === item.id;
    const reasons = item.reasons?.length ? item.reasons.map(reasonLabel).join("；") : "通过硬过滤并进入评分";
    return `<article class="candidate ${selected ? "selected" : item.eligible ? "" : "rejected"}"><div><b>${escapeHTML(item.provider_id || "unknown")} / ${escapeHTML(item.model || item.id || "-")}</b><span>${escapeHTML(reasons)}</span><small>${item.quota ? `${escapeHTML(item.quota.dimension)} ${Number(item.quota.remaining) - Number(item.quota.reserved)} 可用 · ${escapeHTML(item.quota.confidence)}` : "无可用额度证据"}</small></div><div>${item.score !== null ? `<strong>${(Number(item.score) / 100).toFixed(1)}</strong>` : ""}${badge(selected ? "已选择" : item.eligible ? "候补" : "阻断", selected ? "green" : item.eligible ? "blue" : "red")}</div></article>`;
  }).join("");
  const fallback = evaluation.fallback_chain?.length ? evaluation.fallback_chain.join(" → ") : "无可用候补";
  return `<div class="route-summary"><div><span>Request ID</span><code>${escapeHTML(evaluation.request_id)}</code></div><div><span>决策来源</span><b>${escapeHTML(evaluation.source)}</b></div><div><span>Fallback Chain</span><b>${escapeHTML(fallback)}</b></div></div>${evaluation.error ? `<div class="result error"><b>${escapeHTML(evaluation.error.code)}</b><span>${escapeHTML(evaluation.error.message)}</span></div>` : ""}<div class="candidate-list">${rows || `<div class="empty">策略引擎未返回候选，保持 fail closed。</div>`}</div>`;
}

function routing() {
  return `<div class="grid2">${panel("策略评估输入", `<label>业务场景<select id="routeScenario">${scenarioTasks.map((task) => `<option value="${task.id}" ${state.selectedScenario === task.id ? "selected" : ""}>${task.label} · ${task.alias}</option>`).join("")}</select></label><dl><div><dt>免费硬边界</dt><dd>free_only=true</dd></div><div><dt>成本上限</dt><dd>¥0.00</dd></div><div><dt>能力模式</dt><dd>strict</dd></div><div><dt>候选归属</dt><dd>当前 tenant + user</dd></div></dl><button id="evaluateRoute" ${state.routeState === "loading" ? "disabled" : ""}>${state.routeState === "loading" ? "策略引擎评估中…" : "运行只读路由评估"}</button>${state.routeError ? `<div class="result error">${escapeHTML(state.routeError)}</div>` : ""}`)}${panel("候选解释", state.routeEvaluation ? routeExplanation(state.routeEvaluation) : `<div class="empty-state"><b>尚未评估</b><p>点击评估后展示服务端选中项、评分拆解、被拒候选及原因。此操作不预留额度、不签发凭证。</p></div>`)}</div>`;
}
function playground() {
  const protocolNames = { responses: "OpenAI Responses", chat: "Chat Completions", messages: "Anthropic Messages" };
  const result = state.smokeResult ? `<div class="result success"><b>真实桥接返回</b><code>${escapeHTML(state.smokeResult.request_id)}</code><span>${escapeHTML(state.smokeResult.provider_id)} · ${escapeHTML(state.smokeResult.status)} · ${Number(state.smokeResult.cost_microunits || 0)} μ</span></div>` : "";
  const relay = state.relaySecret ? `<div class="key-box"><b>Relay Key 仅显示这一次</b><code>${escapeHTML(state.relaySecret)}</code><button id="hideKey">我已保存，立即隐藏</button></div>` : state.bridge.relay_key_ready ? `<div class="callout">本次服务会话已有 Relay Key。页面不会重新读取明文，可撤销后再生成。</div>` : `<div class="empty">尚未生成本次开发会话 Relay Key。</div>`;
  return `<div class="grid2">${panel("Relay Key", `${relay}<div class="button-row"><button id="createRelay" ${state.bridge.relay_key_ready ? "disabled" : ""}>生成 Relay Key</button><button id="revokeRelay" class="danger" ${!state.bridge.relay_key_ready ? "disabled" : ""}>撤销当前 Key</button></div>`)}
  ${panel("三协议测试", `<label>入口协议<select id="protocol"><option value="responses" ${state.protocol === "responses" ? "selected" : ""}>OpenAI Responses</option><option value="chat" ${state.protocol === "chat" ? "selected" : ""}>Chat Completions</option><option value="messages" ${state.protocol === "messages" ? "selected" : ""}>Anthropic Messages</option></select></label><pre>model: smart-auto\nmax_cost: 0\nprotocol: ${protocolNames[state.protocol]}</pre><button id="runProtocol" ${state.smokeState === "running" ? "disabled" : ""}>${state.smokeState === "running" ? "正在调用…" : "运行真实开发闭环"}</button>${state.smokeState === "error" ? `<div class="result error">${escapeHTML(state.smokeResult?.message || "调用失败")}</div>` : result}`)}</div>`;
}

function receipts() {
  const rows = state.receipts.map((receipt) => {
    const attempts = Array.isArray(receipt.attempts) ? receipt.attempts : [];
    const fallback = attempts.length ? attempts.map((item) => `${item.provider_id || "?"}:${item.status || item.reason || "attempt"}`).join(" → ") : "无回退记录";
    const rate = attempts.find((item) => item.rate_limit)?.rate_limit || receipt.rate_limit || "未上报";
    const cache = receipt.cache?.status || receipt.cache?.result || receipt.cache || "未上报";
    const counterfactual = counterfactualMicrounits(receipt);
    return `<tr><td><code>${escapeHTML(receipt.request_id || "-")}</code></td><td>${escapeHTML(receipt.model_alias || "-")}</td><td>${escapeHTML(receipt.selected_provider || receipt.route?.provider_id || "未派发")}</td><td>${escapeHTML(receipt.status || "-")}</td><td><span title="${escapeHTML(fallback)}">${escapeHTML(fallback)}</span></td><td>${escapeHTML(typeof rate === "string" ? rate : JSON.stringify(rate))}</td><td>${escapeHTML(typeof cache === "string" ? cache : JSON.stringify(cache))}</td><td>${counterfactual > 0 ? `¥${(counterfactual / 1_000_000).toFixed(4)}` : "未计算"}</td><td class="zero">${Number(receipt.cost_microunits || 0) === 0 ? "¥0.00" : `${receipt.cost_microunits} μ`}</td></tr>`;
  }).join("");
  return panel("我的调用回执", `<div class="toolbar"><span class="note">成功、阻断、回退与结算均以服务端回执为准。</span><button id="refreshReceipts">${state.receiptsState === "loading" ? "刷新中…" : "刷新回执"}</button></div>${state.receiptsState === "error" ? `<div class="result error">桥接不可用，未展示伪造回执：${escapeHTML(state.smokeResult?.message || "请求失败")}</div>` : `<div class="table-wrap"><table><thead><tr><th>Request ID</th><th>别名</th><th>渠道</th><th>状态</th><th>Fallback Chain</th><th>Rate Limit</th><th>Cache</th><th>反事实成本</th><th>实际费用</th></tr></thead><tbody>${rows || `<tr><td colspan="9" class="empty">暂无真实回执，先在 API 测试台执行一次调用。</td></tr>`}</tbody></table></div>`}`);
}
function wallet() {
  return `<div class="locked-page">${badge("Release 0 锁定", "orange")}<h2>钱包、充值与平台池均无执行路径</h2><p>当前只允许免费线路与本人 BYOK。不会创建余额、收款、充值、计费扣款或公共算力池。</p><div class="stats compact">${stat("可充值余额", "未启用", "服务端无写接口")}${stat("平台共享池", "未启用", "个人订阅禁止池化")}${stat("对外转售", "未启用", "不提供公共售卖")}</div><button data-locked="钱包与充值">查看锁定说明</button></div>`;
}

function team() {
  const record = state.tenantUI.members;
  const invitations = state.tenantUI.invitations;
  const tenantId = state.auth.identity?.tenant_id || currentTenantId();
  const members = record.data;
  const ownerCount = members.filter((item) => item.role === "owner" && !["disabled", "removed"].includes(item.status)).length;
  const canManage = canManageMembers();
  const mfa = mfaState();
  const memberRows = members.map((member) => {
    const userId = member.user_id || member.id || member.user?.id || "";
    const name = member.display_name || member.name || member.user?.display_name || member.email || userId;
    const status = member.status || "active";
    const isLastOwner = member.role === "owner" && ownerCount <= 1 && !["disabled", "removed"].includes(status);
    const adminBlocked = state.role === "admin" && member.role === "owner";
    const canEdit = canManage && !adminBlocked;
    const memberMFA = member.mfa_status || (member.mfa_required ? "required" : "unknown");
    return `<tr><td><div class="member-name"><b>${escapeHTML(name)}</b><code>${escapeHTML(userId)}</code></div></td><td>${badge(escapeHTML(roleLabels[member.role] || member.role), member.role === "owner" ? "blue" : "gray")}</td><td>${identityStatusBadge(status)}</td><td>${badge(mfaLabel(memberMFA), memberMFA === "verified" || memberMFA === "recent" ? "green" : member.mfa_required ? "orange" : "gray")}</td><td>${isLastOwner ? badge("最后 Owner · 受保护", "orange") : ""}</td><td><div class="row-actions">${canEdit ? `<button data-member-action="edit" data-user-id="${escapeHTML(userId)}" ${isLastOwner ? "disabled" : ""}>调整</button><button class="danger-button" data-member-action="remove" data-user-id="${escapeHTML(userId)}" ${isLastOwner ? "disabled" : ""}>移除</button>` : `<span class="note">${adminBlocked ? "仅 Owner 可管理" : "只读"}</span>`}</div></td></tr>`;
  }).join("");
  const memberBody = record.status === "loading" ? `<div class="empty">正在从成员 API 读取…</div>` : record.status === "error" ? `<div class="result error"><b>成员读取失败</b><span>${escapeHTML(record.error)}</span></div>` : `<div class="table-wrap identity-table"><table><thead><tr><th>成员</th><th>角色</th><th>状态</th><th>MFA</th><th>保护</th><th>操作</th></tr></thead><tbody>${memberRows || `<tr><td colspan="6" class="empty">API 返回空成员集合。创建邀请后，成员接受前不会出现在这里。</td></tr>`}</tbody></table></div>`;
  const invitationRows = invitations.data.map((invitation) => `<tr><td>${escapeHTML(invitation.email || "-")}</td><td>${badge(escapeHTML(roleLabels[invitation.role] || invitation.role || "member"), "gray")}</td><td>${identityStatusBadge(invitation.status || "pending")}</td><td>${escapeHTML(invitation.expires_at || "未返回")}</td><td>${invitation.status === "pending" ? `<button data-invitation-action="revoke" data-invitation-id="${escapeHTML(invitation.id)}">撤销</button>` : `<span class="note">无可用操作</span>`}</td></tr>`).join("");
  const invitationSecret = state.tenantUI.invitationSecret ? `<div class="key-box invite-once"><b>邀请凭证仅显示一次</b><code>${escapeHTML(state.tenantUI.invitationSecret)}</code><button id="hideInvitationSecret">我已保存，立即隐藏</button></div>` : "";
  const invitationBody = invitations.status === "loading" ? `<div class="empty">正在读取邀请…</div>` : invitations.status === "error" ? `<div class="result error"><b>邀请读取失败</b><span>${escapeHTML(invitations.error)}</span></div>` : `<div class="table-wrap identity-table"><table><thead><tr><th>邮箱</th><th>角色</th><th>状态</th><th>过期时间</th><th>操作</th></tr></thead><tbody>${invitationRows || `<tr><td colspan="5" class="empty">暂无待处理邀请，页面没有填充演示账号。</td></tr>`}</tbody></table></div>`;
  const actions = `<div class="admin-source">${sourceChip(record.status === "success" ? "live" : record.status === "error" ? "error" : record.status === "loading" ? "loading" : "idle")}<button id="refreshTeam">刷新</button>${canManage ? `<button class="primary" id="openInvitation" ${!sensitiveActionsAllowed() ? "disabled" : ""}>创建邀请</button>` : ""}</div>`;
  return `<div class="identity-summary"><div><span>当前租户</span><b>${escapeHTML(tenantId || "服务端未返回")}</b></div><div><span>我的角色</span><b>${escapeHTML(roleLabels[state.role] || state.role)}</b></div><div><span>身份安全</span>${badge(mfaLabel(mfa.status), mfa.verified ? "green" : mfa.required ? "orange" : "gray")}</div></div>${state.tenantUI.actionError ? `<div class="result error" role="alert">${escapeHTML(state.tenantUI.actionError)}</div>` : ""}${state.tenantUI.notice ? `<div class="result success" role="status">${escapeHTML(state.tenantUI.notice)}</div>` : ""}${panel("团队成员", memberBody, actions)}${canManage ? panel("成员邀请", `${invitationSecret}${invitationBody}`) : `<div class="boundary"><b>成员视图为只读。</b> 邀请、角色、禁用和移除仅由 Owner/Admin 通过服务端授权执行。</div>`}<div class="boundary"><b>最后 Owner 永久受保护。</b> Owner/Admin/Platform Ops 的敏感操作必须先完成 MFA；前端提示不替代服务端 AC-065/068 强制校验。</div>`;
}

function tenants() {
  const record = state.tenantUI.tenants;
  const items = record.data;
  const selectedId = currentTenantId();
  const selected = items.find((item) => (item.id || item.tenant_id) === selectedId) || null;
  const canCreate = state.role === "owner" || state.role === "platform_ops";
  const canEdit = Boolean(selected) && (state.role === "platform_ops" || selectedId === state.auth.identity?.tenant_id && (state.role === "owner" || state.role === "admin"));
  const mfa = mfaState();
  const rows = items.map((item) => {
    const id = item.id || item.tenant_id || "";
    return `<tr class="${id === selectedId ? "selected-row" : ""}"><td><button class="text-button" data-tenant-select="${escapeHTML(id)}">${escapeHTML(item.name || id)}</button><code>${escapeHTML(id)}</code></td><td>${identityStatusBadge(item.status || "active")}</td><td>${Number(item.member_count ?? item.user_count ?? 0)}</td><td>${escapeHTML(item.domain || item.allowed_domain || "未设置")}</td><td>${Number(item.version || 1)}</td></tr>`;
  }).join("");
  const listBody = record.status === "loading" ? `<div class="empty">正在从 /api/tenants 读取…</div>` : record.status === "error" ? `<div class="result error"><b>租户 API 读取失败</b><span>${escapeHTML(record.error)}</span></div>` : `<div class="table-wrap identity-table"><table><thead><tr><th>租户</th><th>状态</th><th>成员</th><th>域名限制</th><th>版本</th></tr></thead><tbody>${rows || `<tr><td colspan="5" class="empty">API 返回空租户集合。没有用 Bootstrap 或静态租户补位。</td></tr>`}</tbody></table></div>`;
  const listActions = `<div class="admin-source">${sourceChip(record.status === "success" ? "live" : record.status === "error" ? "error" : record.status === "loading" ? "loading" : "idle")}<button id="refreshTenants">刷新</button>${canCreate ? `<button class="primary" id="openTenantCreate" ${!sensitiveActionsAllowed() ? "disabled" : ""}>创建租户</button>` : ""}</div>`;
  const settings = selected ? `<form id="tenantSettingsForm" class="settings-form"><div class="form-grid"><label>租户名称<input name="name" value="${escapeHTML(selected.name || "")}" maxlength="120" required ${!canEdit ? "disabled" : ""}></label><label>状态<select name="status" ${!canEdit ? "disabled" : ""}><option value="active" ${(selected.status || "active") === "active" ? "selected" : ""}>active</option><option value="disabled" ${selected.status === "disabled" ? "selected" : ""}>disabled</option></select></label><label>允许域名<input name="allowed_domain" value="${escapeHTML(selected.allowed_domain || selected.domain || "")}" placeholder="留空表示不限制" ${!canEdit ? "disabled" : ""}></label><label>版本<input name="version" value="${Number(selected.version || 1)}" readonly></label></div><label>变更原因<textarea name="reason" rows="2" maxlength="300" required ${!canEdit ? "disabled" : ""} placeholder="审计事件将记录原因和前后状态哈希"></textarea></label><div class="button-row"><button class="primary" type="submit" ${!canEdit || !sensitiveActionsAllowed() || state.tenantUI.busy ? "disabled" : ""}>保存设置</button>${selectedId === state.auth.identity?.tenant_id && state.role !== "platform_ops" ? `<button type="button" data-view="team">管理团队成员</button>` : ""}</div></form>` : `<div class="empty-state"><b>尚未选择租户</b><p>从服务端租户列表选择一项后查看设置。</p></div>`;
  return `${state.tenantUI.actionError ? `<div class="result error" role="alert">${escapeHTML(state.tenantUI.actionError)}</div>` : ""}${state.tenantUI.notice ? `<div class="result success" role="status">${escapeHTML(state.tenantUI.notice)}</div>` : ""}${panel("租户目录", listBody, listActions)}${panel("租户设置", settings)}<div class="boundary"><b>租户数据以 BFF 返回为准。</b> 跨租户枚举、最后 Owner、禁用和审计必须由服务端执行；当前页面不会通过查询参数伪造角色或租户。</div>${mfa.required && !mfa.verified ? `<div class="boundary"><b>MFA 门禁未满足。</b> 可以读取授权范围内的数据，但创建租户、修改设置和成员敏感操作保持禁用。</div>` : ""}`;
}

function channels() {
  const registry = adminPanel("providers", "Provider Registry 运行态", (items) => {
    const rows = items.map((item) => `<tr><td><code>${escapeHTML(item.id)}</code></td><td>${escapeHTML(item.lifecycle)}</td><td>${Number(item.connection_count || 0)}</td><td>${Number(item.active_connections || 0)}</td></tr>`).join("");
    return `<div class="table-wrap"><table><thead><tr><th>Provider</th><th>生命周期</th><th>连接数</th><th>活动连接</th></tr></thead><tbody>${rows || `<tr><td colspan="4" class="empty">API 返回空集合。</td></tr>`}</tbody></table></div>`;
  });
  const connections = adminPanel("channels", "凭证渠道（已脱敏）", (items) => {
    const rows = items.map((item) => `<tr><td>${escapeHTML(item.name || item.id)}</td><td>${escapeHTML(item.provider_id)}</td><td>${escapeHTML(item.authorization_scope)}</td><td>${escapeHTML(item.status)}</td><td>${item.pooling_allowed ? badge("异常", "red") : badge("禁止池化")}</td></tr>`).join("");
    return `<div class="table-wrap"><table><thead><tr><th>渠道</th><th>Provider</th><th>授权范围</th><th>状态</th><th>池化</th></tr></thead><tbody>${rows || `<tr><td colspan="5" class="empty">API 返回空集合；未用静态样本补位。</td></tr>`}</tbody></table></div>`;
  });
  return `${registry}${connections}<div class="boundary">表格只显示 Control API 返回的脱敏运行态。candidate、test_only、paid_baseline、ended 与 unknown 均不能进入免费生产路由。</div>`;
}

function operations() {
  const online = state.bridge.gateway === "online" && state.bridge.control === "online";
  const healthStatus = online ? "live" : "error";
  const health = `<div class="ops">${["Web Console", "Gateway", "Control API", "Policy Engine", "Transport Adapter", "PostgreSQL", "Redis", "Mock Provider"].map((name, index) => `<article><b>${name}</b><span>${index < 3 && online ? "health API 可达" : "等待独立健康证据"}</span></article>`).join("")}</div>`;
  const operationsAPI = adminPanel("operations", "请求与预留运行态", (items) => {
    const rows = items.map((item) => `<tr><td>${escapeHTML(item.kind)}</td><td><code>${escapeHTML(item.request_id || item.id)}</code></td><td>${escapeHTML(item.model_alias || "-")}</td><td>${escapeHTML(item.status)}</td><td>${escapeHTML(item.error_code || "-")}</td></tr>`).join("");
    return `<div class="table-wrap"><table><thead><tr><th>类型</th><th>Request ID</th><th>模型别名</th><th>状态</th><th>错误码</th></tr></thead><tbody>${rows || `<tr><td colspan="5" class="empty">API 返回空集合。</td></tr>`}</tbody></table></div>`;
  });
  return `<div class="section-source"><b>服务健康</b>${sourceChip(healthStatus)}<span>来自 /healthz，仅证明开发可达性</span></div>${health}${operationsAPI}<div class="grid2">${panel("容量门槛 · 规则基线", `<div class="admin-source">${sourceChip("mock")}</div><dl><div><dt>非流式目标</dt><dd>500 RPS</dd></div><div><dt>SSE 目标</dt><dd>1,000 并发</dd></div><div><dt>额度超卖</dt><dd>必须为 0</dd></div></dl>`)}${panel("证据边界", `<p>${online ? "开发桥接可达；这不等于容量验收通过。" : "Gateway / Control 尚未同时在线。"}</p><div class="boundary">没有负载与长连接报告时，容量状态保持未验证。</div>`)}</div>`;
}

function security() {
  const events = adminPanel("security", "安全事件", (items) => {
    const rows = items.map((item) => `<tr><td>${escapeHTML(item.type)}</td><td>${escapeHTML(item.severity)}</td><td>${escapeHTML(item.actor_role)}</td><td>${escapeHTML(item.resource_type)}</td><td><code>${escapeHTML(item.resource_id)}</code></td></tr>`).join("");
    return `<div class="table-wrap"><table><thead><tr><th>事件</th><th>级别</th><th>角色</th><th>资源</th><th>资源 ID</th></tr></thead><tbody>${rows || `<tr><td colspan="5" class="empty">API 返回空集合。</td></tr>`}</tbody></table></div>`;
  });
  const baseline = panel("安全控制基线", `<div class="section-source">${sourceChip("mock")}<span>本地规则说明，不是事件 API 数据</span></div><ul class="checks"><li>AES-256-GCM 与 tenant/user/connection AAD</li><li>Relay Key 只存 digest、prefix、fingerprint 与末四位</li><li>一次性 credential grant 绑定 request 与 provider host</li><li>Registry allowlist 与 SSRF 私网阻断</li><li>回执不记录正文、Authorization 或上游 Key</li></ul><div class="boundary">不接收密码、Cookie、验证码和消费者订阅登录态；未知授权范围一律 fail closed。</div>`);
  return `${events}${baseline}`;
}

function scout() {
  return `${panel("算力猎手 Agent", `<div class="proposal"><b>B.AI 活动政策待复核</b>${badge("提案", "orange")}<p>检查官方定价、条款、地区可达性、训练标记与重置窗口。</p><button data-locked="Agent 自动上线">只读查看提案</button></div><div class="proposal"><b>GitHub Models 墓碑复核</b>${badge("墓碑", "gray")}<p>保留结束时间、来源与替代路线，不从记录中删除。</p></div>`) }<div class="boundary"><b>Agent 只提案，不上线。</b> 自动注册账号、绕过验证和自动对外售卖永久关闭。</div>`;
}

function compliance() {
  return panel("Release 0 发布闸门", `<div class="gates"><label><input type="checkbox" checked disabled> 私有 BYOK 与免费硬边界</label><label><input type="checkbox" checked disabled> 三协议开发桥接存在</label><label><input type="checkbox" disabled> PostgreSQL / Redis 生产持久化验收</label><label><input type="checkbox" disabled> 500 RPS / 1,000 SSE 压测</label><label><input type="checkbox" disabled> 真实供应商条款与额度复核</label></div><div class="boundary">unknown 在免费模式与商业租户下一律不可用。设计完成、容器启动或 Mock 成功都不等于生产发布通过。</div>`);
}

const renderers = { overview, sources, scenarios, gateway, routing, playground, receipts, wallet, team, tenants, channels, operations, security, scout, compliance };

function identityModal() {
  const dialog = state.tenantUI.dialog;
  if (!dialog) return "";
  let body = "";
  if (dialog.kind === "invite") {
    const roles = state.role === "owner" ? ["member", "admin", "owner"] : ["member", "admin"];
    body = `<form id="invitationForm" class="modal identity-modal"><header><h2>创建成员邀请</h2><button type="button" id="closeIdentityDialog" aria-label="关闭邀请窗口" title="关闭">×</button></header><label>邮箱<input name="email" type="email" autocomplete="off" maxlength="320" required></label><label>角色<select name="role">${roles.map((role) => `<option value="${role}">${escapeHTML(roleLabels[role])}</option>`).join("")}</select></label><label>有效天数<input name="expires_in_days" type="number" min="1" max="30" value="7" required></label><label>邀请原因<textarea name="reason" rows="3" maxlength="300" required></textarea></label><p class="note">邀请必须由服务端生成单次、限时凭证；页面只展示一次返回值，不保存摘要或明文。</p><button class="primary" type="submit" ${state.tenantUI.busy ? "disabled" : ""}>生成邀请</button></form>`;
  } else if (dialog.kind === "create-tenant") {
    body = `<form id="createTenantForm" class="modal identity-modal"><header><h2>创建租户</h2><button type="button" id="closeIdentityDialog" aria-label="关闭创建租户窗口" title="关闭">×</button></header><label>租户名称<input name="name" maxlength="120" required></label><label>租户标识<input name="slug" pattern="[a-z0-9][a-z0-9-]{1,62}" placeholder="team-name" required></label><label>允许域名<input name="allowed_domain" placeholder="example.com，可留空"></label><label>创建原因<textarea name="reason" rows="3" maxlength="300" required></textarea></label><button class="primary" type="submit" ${state.tenantUI.busy ? "disabled" : ""}>创建租户</button></form>`;
  } else if (dialog.kind === "member") {
    const member = dialog.member;
    const roles = state.role === "owner" ? ["member", "admin", "owner"] : ["member", "admin"];
    body = `<form id="memberActionForm" class="modal identity-modal"><header><h2>${dialog.operation === "remove" ? "移除成员" : "调整成员"}</h2><button type="button" id="closeIdentityDialog" aria-label="关闭成员操作窗口" title="关闭">×</button></header><div class="identity-target"><b>${escapeHTML(member.display_name || member.name || member.email || member.user_id)}</b><code>${escapeHTML(member.user_id || member.id)}</code></div>${dialog.operation === "remove" ? `<div class="boundary"><b>移除会立即失效。</b> 服务端必须同步撤销会话、Relay Key、credential grant 和缓存。</div>` : `<label>角色<select name="role">${roles.map((role) => `<option value="${role}" ${member.role === role ? "selected" : ""}>${escapeHTML(roleLabels[role])}</option>`).join("")}</select></label><label>状态<select name="status"><option value="active" ${(member.status || "active") === "active" ? "selected" : ""}>active</option><option value="disabled" ${member.status === "disabled" ? "selected" : ""}>disabled</option></select></label>`}<input type="hidden" name="user_id" value="${escapeHTML(member.user_id || member.id)}"><input type="hidden" name="version" value="${Number(member.version || 1)}"><label>操作原因<textarea name="reason" rows="3" maxlength="300" required></textarea></label>${member.role === "owner" ? `<p class="note">服务端将执行最后 Owner 保护；前端禁用状态不是唯一防线。</p>` : ""}<button class="${dialog.operation === "remove" ? "danger-submit" : "primary"}" type="submit" ${state.tenantUI.busy ? "disabled" : ""}>${dialog.operation === "remove" ? "确认移除" : "保存变更"}</button></form>`;
  } else if (dialog.kind === "revoke-invitation") {
    body = `<form id="revokeInvitationForm" class="modal identity-modal"><header><h2>撤销邀请</h2><button type="button" id="closeIdentityDialog" aria-label="关闭撤销邀请窗口" title="关闭">×</button></header><p>撤销后该邀请不能再兑换。</p><input type="hidden" name="invitation_id" value="${escapeHTML(dialog.invitation.id)}"><label>撤销原因<textarea name="reason" rows="3" maxlength="300" required></textarea></label><button class="danger-submit" type="submit" ${state.tenantUI.busy ? "disabled" : ""}>确认撤销</button></form>`;
  }
  return `<div class="overlay identity-overlay" role="presentation"><div class="identity-dialog-stack">${state.tenantUI.actionError ? `<div class="result error" role="alert">${escapeHTML(state.tenantUI.actionError)}</div>` : ""}${body}</div></div>`;
}

function modal() {
  return `<div class="overlay" role="presentation"><form id="connectionForm" class="modal"><header><h2>添加 BYOK 连接</h2><button type="button" id="closeModal" aria-label="关闭 BYOK 连接向导" title="关闭">×</button></header><label>供应商<select name="provider_id"><option value="mock-free">Release 0 Mock Provider</option></select></label><label>连接名称<input name="name" required value="浏览器闭环连接"></label><label>Mock API Key<input name="credential" required type="password" autocomplete="off" placeholder="输入本地测试值，响应不会回显"></label><label>授权范围<select disabled><option>本人持有 member_owned</option></select></label><p class="note">当前运行态仅开放本地 Mock。凭证只发送到本机 Control API，并以 AES-GCM + 归属 AAD 加密；页面和响应不回显明文。本弹窗不接受密码、Cookie、验证码或订阅登录态。</p><button type="submit" class="primary">加密保存并验证</button></form></div>`;
}

function loginView() {
  if (state.auth.status === "checking") {
    return `<main class="login-page"><section class="login-box"><div class="login-brand">P</div><h1>Token Passport</h1><p>正在验证会话...</p></section></main>`;
  }
  const unavailable = !state.auth.configured;
  return `<main class="login-page"><form id="loginForm" class="login-box"><div class="login-brand">P</div><h1>Token Passport</h1><p>受邀团队登录</p>${state.auth.error ? `<div class="login-error" role="alert">${escapeHTML(state.auth.error)}</div>` : ""}<label>邮箱<input name="email" type="email" autocomplete="username" required ${unavailable ? "disabled" : ""}></label><label>密码<input name="password" type="password" autocomplete="current-password" required ${unavailable ? "disabled" : ""}></label><button class="primary" type="submit" ${unavailable ? "disabled" : ""}>登录</button>${unavailable ? `<small>邀请账号尚未配置，请联系团队 Owner。</small>` : ""}<div class="login-boundary">仅接受本人或组织授权的 API Key，不接收上游平台密码、Cookie、验证码或消费者订阅登录态。</div></form></main>`;
}

function render() {
  if (state.auth.status !== "authenticated") {
    el("app").innerHTML = loginView();
    bind();
    return;
  }
  const allowed = new Set(roleViews[state.role] || []);
  if (!allowed.has(state.view)) state.view = roleViews[state.role]?.[0] || "overview";
  const current = views.find((item) => item[0] === state.view) || views[0];
  const userNav = views.filter((item) => item[3] === "user" && allowed.has(item[0]));
  const adminNav = views.filter((item) => item[3] === "admin" && allowed.has(item[0]));
  const statusTone = state.bridge.gateway === "online" && state.bridge.control === "online" ? "online" : "offline";
  const pageDescription = current[3] === "admin"
    ? `管理数据按 ${state.role} 服务端会话从 Control API 读取；403 与故障不会由静态样本替代。`
    : "免费路由、凭证归属与调用证据保持可检查，失败时明确降级。";
  const copilotAllowed = state.role !== "platform_ops";
  const account = `<div class="account"><span><b>${escapeHTML(state.auth.identity.display_name || state.auth.identity.email)}</b><small>${escapeHTML(roleLabels[state.role] || state.role)}</small></span>${copilotAllowed && !state.copilotOpen ? `<button class="mobile-copilot" id="openCopilotMobile" title="打开 Copilot 平台助手" aria-label="打开 Copilot 平台助手">C</button>` : ""}<button id="logout" title="退出登录" aria-label="退出登录">退出</button></div>`;
  const dataBanner = state.catalogState === "success" ? "" : `<div class="banner"><b>数据尚未就绪</b><span>正在读取服务端目录、连接和回执；不会用演示数字补位。</span></div>`;
  el("app").innerHTML = `<div class="shell ${copilotAllowed && state.copilotOpen ? "copilot-expanded" : ""}"><aside><div class="brand"><span>P</span><div><b>Token Passport</b><small>Release 0 · 私有 BYOK</small></div></div>${userNav.length ? `<div class="nav-title">用户台</div><nav>${userNav.map(navButton).join("")}</nav>` : ""}${adminNav.length ? `<div class="nav-title">管理后台</div><nav>${adminNav.map(navButton).join("")}</nav>` : ""}<footer>免费优先 · ¥0.00 硬上限<br>钱包 / 平台池 / 转售锁定</footer></aside><main><header class="topbar"><div><b>${current[1]}</b><span class="bridge ${statusTone}">${statusTone === "online" ? "开发桥接在线" : state.bridge.mode === "checking" ? "正在检查桥接" : "桥接未验证"}</span></div>${account}</header>${dataBanner}<div class="content"><div class="page-head"><h1>${current[1]}</h1><p>${pageDescription}</p></div>${renderers[state.view]()}</div></main>${copilotAllowed && state.copilotOpen ? copilot() : ""}</div>${copilotAllowed && state.copilotOpen && window.matchMedia("(max-width: 1280px)").matches ? `<button class="copilot-scrim" id="copilotScrim" aria-label="关闭 Copilot 平台助手"></button>` : ""}${copilotAllowed && !state.copilotOpen ? `<button class="copilot-launcher" id="openCopilot" aria-label="打开 Copilot 平台助手" title="打开 Copilot 平台助手"><span aria-hidden="true">C</span><b>Copilot</b></button>` : ""}${state.modal ? modal() : ""}${state.tenantUI.dialog ? identityModal() : ""}${state.toast ? `<div class="toast" role="status">${escapeHTML(state.toast)}</div>` : ""}`;
  bind();
}

function navButton(item) {
  return `<button class="nav ${state.view === item[0] ? "active" : ""}" data-view="${item[0]}"><span aria-hidden="true">${item[2]}</span><span>${item[1]}</span></button>`;
}

async function loadStatus() {
  try {
    state.bridge = await api("/dev/status");
    if (state.bridge.gateway === "online" && state.bridge.control === "online") state.copilotError = "";
  } catch (error) {
    state.bridge = { mode: "unavailable", gateway: "offline", control: "offline", relay_key_ready: false };
    state.copilotError = `服务检查失败：${error.message}`;
  }
  render();
}

async function loadCatalog(silent = false) {
  state.catalogState = "loading";
  if (!silent) render();
  try {
    const result = await client.getCatalog();
    state.catalog = Array.isArray(result.data) ? result.data : [];
    state.catalogState = "success";
    state.catalogError = "";
  } catch (error) {
    state.catalog = [];
    state.catalogState = "error";
    state.catalogError = error.message;
  }
  if (!silent) render();
}

async function loadConnections(silent = false) {
  state.connectionsState = "loading";
  if (!silent) render();
  try {
    const result = await client.listConnections();
    state.connections = Array.isArray(result.data) ? result.data : [];
    state.connectionsState = "success";
  } catch {
    state.connections = [];
    state.connectionsState = "error";
  }
  if (!silent) render();
}

async function loadConsoleData() {
  await Promise.all([loadCatalog(true), loadConnections(true), refreshReceipts(true)]);
  render();
}
async function loadTenants(force = false) {
  const record = state.tenantUI.tenants;
  if (!force && ["loading", "success"].includes(record.status)) return;
  state.tenantUI.tenants = { status: "loading", data: [], error: "" };
  render();
  try {
    const result = await client.listTenants();
    const items = responseItems(result, "tenants");
    state.tenantUI.tenants = { status: "success", data: items, error: "" };
    const ownTenant = state.auth.identity?.tenant_id || "";
    if (!state.tenantUI.selectedTenantId) state.tenantUI.selectedTenantId = items.some((item) => (item.id || item.tenant_id) === ownTenant) ? ownTenant : (items[0]?.id || items[0]?.tenant_id || ownTenant);
  } catch (error) {
    state.tenantUI.tenants = { status: "error", data: [], error: error.message };
  }
  render();
}

async function loadTenantWorkspace(tenantId, force = false) {
  if (!tenantId) {
    state.tenantUI.members = { status: "error", data: [], error: "会话未返回 tenant_id。", tenantId: "" };
    render();
    return;
  }
  if (!force && state.tenantUI.members.status === "success" && state.tenantUI.members.tenantId === tenantId) return;
  state.tenantUI.members = { status: "loading", data: [], error: "", tenantId };
  if (canManageMembers()) state.tenantUI.invitations = { status: "loading", data: [], error: "", tenantId };
  render();
  const memberPromise = client.listTenantMembers(tenantId).then((result) => {
    state.tenantUI.members = { status: "success", data: responseItems(result, "members"), error: "", tenantId };
  }).catch((error) => {
    state.tenantUI.members = { status: "error", data: [], error: error.message, tenantId };
  });
  const invitationPromise = canManageMembers() ? client.listTenantInvitations(tenantId).then((result) => {
    state.tenantUI.invitations = { status: "success", data: responseItems(result, "invitations"), error: "", tenantId };
  }).catch((error) => {
    state.tenantUI.invitations = { status: "error", data: [], error: error.message, tenantId };
  }) : Promise.resolve();
  await Promise.all([memberPromise, invitationPromise]);
  render();
}

function loadIdentityView(view, force = false) {
  if (view === "tenants") return loadTenants(force);
  if (view === "team") return loadTenantWorkspace(state.auth.identity?.tenant_id || "", force);
  return Promise.resolve();
}

async function loadAdminResource(resource, force = false) {
  const key = `${state.role}:${resource}`;
  const current = state.admin[key];
  if (!force && current && ["loading", "live", "mock", "forbidden"].includes(current.status)) return;
  state.admin[key] = { status: "loading", data: [], message: "" };
  render();
  try {
    const result = await api(`/dev/admin/${resource}`);
    state.admin[key] = {
      status: result.source === "mock" ? "mock" : "live",
      data: Array.isArray(result.data) ? result.data : [],
      tenantId: result.tenant_id,
      identity: result.identity,
      message: "",
    };
  } catch (error) {
    state.admin[key] = {
      status: error.status === 403 ? "forbidden" : "error",
      data: [],
      message: error.message,
    };
  }
  render();
}

function loadAdminView(view, force = false) {
  const resources = adminViewResources[view] || [];
  return Promise.all(resources.map((resource) => loadAdminResource(resource, force)));
}

async function createRelay() {
  try {
    const result = await api("/dev/relay-keys", { method: "POST", body: "{}" });
    state.relaySecret = result.secret;
    state.relayMeta = result.relay_key;
    state.bridge.relay_key_ready = Boolean(result.display_once);
    state.copilotError = "";
    render();
  } catch (error) {
    state.copilotError = `Relay Key 生成失败：${error.message}`;
    notify(state.copilotError);
  }
}

async function revokeRelay() {
  try {
    await api("/dev/relay-keys/current", { method: "DELETE" });
    state.relaySecret = "";
    state.relayMeta = null;
    state.bridge.relay_key_ready = false;
    notify("当前 Relay Key 已撤销");
  } catch (error) { notify(`撤销失败：${error.message}`); }
}

async function runProtocol() {
  state.smokeState = "running";
  state.smokeResult = null;
  render();
  try {
    state.smokeResult = await api("/dev/smoke", { method: "POST", body: JSON.stringify({ protocol: state.protocol }) });
    state.smokeState = "success";
    state.copilotError = "";
  } catch (error) {
    if (error.status === 410) {
      state.relaySecret = "";
      state.relayMeta = null;
      state.bridge.relay_key_ready = false;
    }
    state.smokeResult = { message: error.message };
    state.smokeState = "error";
    state.copilotError = `协议测试失败：${error.message}`;
  }
  render();
}

async function refreshReceipts(silent = false) {
  state.receiptsState = "loading";
  if (!silent) render();
  try {
    const result = await client.listReceipts();
    state.receipts = Array.isArray(result) ? result : result.data || result.receipts || [];
    state.receiptsState = "success";
    state.copilotError = "";
  } catch (error) {
    state.receiptsState = "error";
    state.smokeResult = { message: error.message };
    state.copilotError = `回执读取失败：${error.message}`;
  }
  if (!silent) render();
}
async function createConnection(event) {
  event.preventDefault();
  const form = event.target;
  const credential = form.elements.credential.value;
  try {
    state.connectionResult = await client.createConnection({ provider_id: form.elements.provider_id.value, name: form.elements.name.value, credential });
    form.reset();
    state.modal = false;
    state.copilotError = "";
    await loadConnections(true);
    notify("本地 Mock 凭证已加密、验证且未回显");
  } catch (error) {
    form.elements.credential.value = "";
    state.copilotError = `连接验证失败：${error.message}`;
    notify(`连接验证失败：${error.message}`);
  }
}

function refreshCopilotPanel() {
  const panelNode = el("copilotPanel");
  if (!panelNode) return;
  panelNode.outerHTML = copilot();
  bindCopilot();
  const messages = el("copilotMessages");
  if (messages) messages.scrollTop = messages.scrollHeight;
}

async function submitCopilot(event) {
  event.preventDefault();
  const input = el("copilotInput");
  const message = input.value.trim();
  if (!message || state.copilotBusy) return;
  state.copilotMessages.push({ role: "user", text: message });
  state.copilotBusy = "chat";
  state.copilotError = "";
  state.copilotAction = null;
  state.copilotProposal = null;
  refreshCopilotPanel();
  try {
    const result = await client.chat(message, state.selectedScenario);
    state.copilotMessages.push({ role: "assistant", text: result.reply || "没有可显示的回答。" });
    state.copilotAction = result.action || null;
    state.copilotProposal = result.proposal || null;
  } catch (error) {
    state.copilotError = error.message;
    state.copilotMessages.push({ role: "assistant", text: `请求失败：${error.message}` });
  } finally {
    state.copilotBusy = "";
    refreshCopilotPanel();
  }
}

async function confirmCopilotProposal() {
  if (!state.copilotProposal || state.copilotBusy) return;
  state.copilotBusy = "proposal";
  refreshCopilotPanel();
  try {
    const result = await client.confirmProposal(state.copilotProposal.id);
    state.copilotProposal = { ...state.copilotProposal, confirmed: Boolean(result.confirmed) };
    state.copilotMessages.push({ role: "assistant", text: "提案已由你确认，但 Release 0 按边界没有执行策略写入。" });
  } catch (error) {
    state.copilotError = error.message;
  } finally {
    state.copilotBusy = "";
    refreshCopilotPanel();
  }
}

async function evaluateRoute(scenario = state.selectedScenario) {
  state.selectedScenario = scenario;
  state.routeState = "loading";
  state.routeError = "";
  render();
  try {
    state.routeEvaluation = await client.evaluatePolicy(scenario);
    state.routeState = "success";
  } catch (error) {
    state.routeEvaluation = null;
    state.routeState = "error";
    state.routeError = error.message;
  }
  render();
}
function closeIdentityDialog() {
  state.tenantUI.dialog = null;
  state.tenantUI.actionError = "";
  render();
}

function beginIdentityAction(label) {
  if (!requireSensitiveAccess()) return false;
  state.tenantUI.busy = label;
  state.tenantUI.actionError = "";
  state.tenantUI.notice = "";
  render();
  return true;
}

async function submitInvitation(event) {
  event.preventDefault();
  if (!beginIdentityAction("invite")) return;
  const form = event.target;
  const tenantId = state.auth.identity?.tenant_id || currentTenantId();
  try {
    const result = await client.createTenantInvitation(tenantId, { email: form.elements.email.value.trim(), role: form.elements.role.value, expires_in_days: Number(form.elements.expires_in_days.value), reason: form.elements.reason.value.trim() });
    state.tenantUI.invitationSecret = result?.invitation_url || result?.token || result?.secret || "";
    state.tenantUI.dialog = null;
    state.tenantUI.notice = state.tenantUI.invitationSecret ? "邀请已创建，凭证仅显示一次。" : "邀请已创建；服务端未返回可展示的明文凭证。";
    await loadTenantWorkspace(tenantId, true);
  } catch (error) {
    state.tenantUI.actionError = error.message;
  } finally {
    state.tenantUI.busy = "";
    render();
  }
}

async function submitTenantCreate(event) {
  event.preventDefault();
  if (!beginIdentityAction("create-tenant")) return;
  const form = event.target;
  try {
    const result = await client.createTenant({ name: form.elements.name.value.trim(), slug: form.elements.slug.value.trim(), allowed_domain: form.elements.allowed_domain.value.trim() || null, reason: form.elements.reason.value.trim() });
    const tenant = result?.tenant || result?.data || result || {};
    state.tenantUI.selectedTenantId = tenant.id || tenant.tenant_id || "";
    state.tenantUI.dialog = null;
    state.tenantUI.notice = "租户已由服务端创建。";
    await loadTenants(true);
  } catch (error) {
    state.tenantUI.actionError = error.message;
  } finally {
    state.tenantUI.busy = "";
    render();
  }
}

async function submitTenantSettings(event) {
  event.preventDefault();
  if (!beginIdentityAction("tenant-settings")) return;
  const form = event.target;
  const tenantId = currentTenantId();
  try {
    await client.updateTenant(tenantId, { name: form.elements.name.value.trim(), status: form.elements.status.value, allowed_domain: form.elements.allowed_domain.value.trim() || null, version: Number(form.elements.version.value), reason: form.elements.reason.value.trim() });
    state.tenantUI.notice = "租户设置已由服务端保存。";
    await loadTenants(true);
  } catch (error) {
    state.tenantUI.actionError = error.message;
  } finally {
    state.tenantUI.busy = "";
    render();
  }
}

async function submitMemberAction(event) {
  event.preventDefault();
  if (!beginIdentityAction("member")) return;
  const form = event.target;
  const tenantId = state.auth.identity?.tenant_id || currentTenantId();
  const userId = form.elements.user_id.value;
  const dialog = state.tenantUI.dialog;
  try {
    const common = { reason: form.elements.reason.value.trim(), version: Number(form.elements.version.value) };
    if (dialog.operation === "remove") await client.removeTenantMember(tenantId, userId, common);
    else await client.updateTenantMember(tenantId, userId, { ...common, role: form.elements.role.value, status: form.elements.status.value });
    state.tenantUI.dialog = null;
    state.tenantUI.notice = dialog.operation === "remove" ? "成员已由服务端移除。" : "成员角色或状态已由服务端更新。";
    await loadTenantWorkspace(tenantId, true);
  } catch (error) {
    state.tenantUI.actionError = error.message;
  } finally {
    state.tenantUI.busy = "";
    render();
  }
}

async function submitInvitationRevoke(event) {
  event.preventDefault();
  if (!beginIdentityAction("revoke-invitation")) return;
  const form = event.target;
  const tenantId = state.auth.identity?.tenant_id || currentTenantId();
  try {
    await client.revokeTenantInvitation(tenantId, form.elements.invitation_id.value, { reason: form.elements.reason.value.trim() });
    state.tenantUI.dialog = null;
    state.tenantUI.notice = "邀请已由服务端撤销。";
    await loadTenantWorkspace(tenantId, true);
  } catch (error) {
    state.tenantUI.actionError = error.message;
  } finally {
    state.tenantUI.busy = "";
    render();
  }
}

function bindCopilot() {
  el("closeCopilot")?.addEventListener("click", () => { state.copilotOpen = false; render(); });
  el("copilotForm")?.addEventListener("submit", submitCopilot);
  el("confirmCopilotProposal")?.addEventListener("click", () => { void confirmCopilotProposal(); });
  document.querySelectorAll("[data-copilot-view]").forEach((node) => node.addEventListener("click", () => navigate(node.dataset.copilotView)));
}

function bind() {
  document.querySelectorAll("[data-view]").forEach((node) => node.addEventListener("click", () => navigate(node.dataset.view)));
  document.querySelectorAll("[data-locked]").forEach((node) => node.addEventListener("click", () => notify(`${node.dataset.locked}在 Release 0 保持锁定，无服务端执行路径`)));
  document.querySelectorAll("[data-admin-refresh]").forEach((node) => node.addEventListener("click", () => { void loadAdminResource(node.dataset.adminRefresh, true); }));
  document.querySelectorAll("[data-catalog-filter]").forEach((node) => node.addEventListener("click", () => { state.catalogFilter = node.dataset.catalogFilter; render(); }));
  document.querySelectorAll("[data-scenario]").forEach((node) => node.addEventListener("click", () => { state.selectedScenario = node.dataset.scenario; state.routeEvaluation = null; render(); }));
  document.querySelectorAll("[data-tenant-select]").forEach((node) => node.addEventListener("click", () => { state.tenantUI.selectedTenantId = node.dataset.tenantSelect; state.tenantUI.actionError = ""; render(); }));
  document.querySelectorAll("[data-member-action]").forEach((node) => node.addEventListener("click", () => {
    const member = state.tenantUI.members.data.find((item) => (item.user_id || item.id) === node.dataset.userId);
    if (member && requireSensitiveAccess()) { state.tenantUI.dialog = { kind: "member", operation: node.dataset.memberAction, member }; render(); }
  }));
  document.querySelectorAll("[data-invitation-action]").forEach((node) => node.addEventListener("click", () => {
    const invitation = state.tenantUI.invitations.data.find((item) => item.id === node.dataset.invitationId);
    if (invitation && requireSensitiveAccess()) { state.tenantUI.dialog = { kind: "revoke-invitation", invitation }; render(); }
  }));
  el("refreshTeam")?.addEventListener("click", () => { void loadTenantWorkspace(state.auth.identity?.tenant_id || "", true); });
  el("refreshTenants")?.addEventListener("click", () => { void loadTenants(true); });
  el("openInvitation")?.addEventListener("click", () => { if (requireSensitiveAccess()) { state.tenantUI.dialog = { kind: "invite" }; render(); } });
  el("openTenantCreate")?.addEventListener("click", () => { if (requireSensitiveAccess()) { state.tenantUI.dialog = { kind: "create-tenant" }; render(); } });
  el("hideInvitationSecret")?.addEventListener("click", () => { state.tenantUI.invitationSecret = ""; render(); });
  el("closeIdentityDialog")?.addEventListener("click", closeIdentityDialog);
  el("invitationForm")?.addEventListener("submit", submitInvitation);
  el("createTenantForm")?.addEventListener("submit", submitTenantCreate);
  el("tenantSettingsForm")?.addEventListener("submit", submitTenantSettings);
  el("memberActionForm")?.addEventListener("submit", submitMemberAction);
  el("revokeInvitationForm")?.addEventListener("submit", submitInvitationRevoke);
  el("loginForm")?.addEventListener("submit", login);
  el("logout")?.addEventListener("click", logout);
  el("openConnection")?.addEventListener("click", () => { state.modal = true; render(); });
  el("emptyAddConnection")?.addEventListener("click", () => { state.modal = true; render(); });
  el("closeModal")?.addEventListener("click", () => { state.modal = false; render(); });
  el("connectionForm")?.addEventListener("submit", createConnection);
  el("evaluateRoute")?.addEventListener("click", () => { void evaluateRoute(); });
  el("evaluateScenario")?.addEventListener("click", () => { void evaluateRoute(state.selectedScenario); });
  el("routeScenario")?.addEventListener("change", (event) => { state.selectedScenario = event.target.value; state.routeEvaluation = null; state.routeError = ""; render(); });
  el("createRelay")?.addEventListener("click", createRelay);
  el("revokeRelay")?.addEventListener("click", revokeRelay);
  el("hideKey")?.addEventListener("click", () => { state.relaySecret = ""; render(); });
  el("protocol")?.addEventListener("change", (event) => { state.protocol = event.target.value; state.smokeState = "idle"; state.smokeResult = null; render(); });
  el("runProtocol")?.addEventListener("click", runProtocol);
  el("refreshReceipts")?.addEventListener("click", () => { void refreshReceipts(); });
  el("openCopilot")?.addEventListener("click", () => { state.copilotOpen = true; render(); });
  el("openCopilotMobile")?.addEventListener("click", () => { state.copilotOpen = true; render(); });
  el("copilotScrim")?.addEventListener("click", () => { state.copilotOpen = false; render(); });
  bindCopilot();
}
async function loadSession() {
  try {
    const session = await api("/auth/session");
    if (!session.authenticated) {
      state.auth = { status: "anonymous", configured: session.configured !== false, identity: null, csrfToken: "", error: "" };
      render();
      return;
    }
    state.auth = { status: "authenticated", configured: true, identity: session.identity, csrfToken: session.csrf_token, error: "" };
    state.role = session.identity.role;
    render();
    await loadStatus();
    await loadConsoleData();
  } catch (error) {
    state.auth = { status: "anonymous", configured: true, identity: null, csrfToken: "", error: error.message };
    render();
  }
}

async function login(event) {
  event.preventDefault();
  const form = event.target;
  const submit = form.querySelector('button[type="submit"]');
  submit.disabled = true;
  try {
    const result = await api("/auth/login", {
      method: "POST",
      body: JSON.stringify({ email: form.elements.email.value, password: form.elements.password.value }),
    });
    form.elements.password.value = "";
    state.auth = { status: "authenticated", configured: true, identity: result.identity, csrfToken: result.csrf_token, error: "" };
    state.role = result.identity.role;
    state.view = roleViews[state.role]?.[0] || "overview";
    render();
    await loadStatus();
    await loadConsoleData();
  } catch (error) {
    form.elements.password.value = "";
    state.auth.error = error.message;
    render();
  }
}

async function logout() {
  try {
    await api("/auth/logout", { method: "POST", body: "{}" });
  } catch {}
  state.auth = { status: "anonymous", configured: true, identity: null, csrfToken: "", error: "" };
  state.role = "";
  state.relaySecret = "";
  state.relayMeta = null;
  state.catalog = [];
  state.connections = [];
  state.receipts = [];
  state.routeEvaluation = null;
  state.routeError = "";
  state.copilotMessages = [];
  state.copilotProposal = null;
  state.admin = {};
  state.tenantUI = {
    tenants: { status: "idle", data: [], error: "" },
    members: { status: "idle", data: [], error: "", tenantId: "" },
    invitations: { status: "idle", data: [], error: "", tenantId: "" },
    selectedTenantId: "", dialog: null, busy: "", actionError: "", notice: "", invitationSecret: "",
  };
  render();
}

render();
void loadSession();
