import type {
  AdminSnapshot,
  DashboardSnapshot,
  ProviderRecord,
  Receipt,
  RouteEvaluation,
  TeamMember,
} from "../types.js";

export const dashboardFixture: DashboardSnapshot = {
  environment: "mock",
  measuredTokens: 1420000,
  documentedTokens: 1800000,
  rateWindow: { label: "速率窗口", value: "96 次 / 18 秒", timezone: "供应商时区" },
  requestCount: 2147,
  freeCompletionRate: 96.3,
  blockedCount: 17,
  activeConnections: 2,
};

export const providerFixtures: ProviderRecord[] = [
  { id: "groq", name: "Groq", tier: "A", capability: "文本 / 工具", quotaShape: "rate_only", status: "connected", reviewedAt: "2026-08-26", reset: "滚动速率窗口", teamSharing: "member_owned" },
  { id: "gemini", name: "Gemini API", tier: "A", capability: "文本 / 视觉", quotaShape: "documented", status: "connected", reviewedAt: "2026-08-26", reset: "以官方控制台为准", teamSharing: "member_owned" },
  { id: "cloudflare", name: "Cloudflare Workers AI", tier: "A", capability: "文本 / Embeddings", quotaShape: "documented", status: "available", reviewedAt: "2026-08-26", reset: "UTC", teamSharing: "organization_authorized" },
  { id: "openrouter", name: "OpenRouter", tier: "A", capability: "多模型聚合", quotaShape: "rate_only", status: "available", reviewedAt: "2026-08-26", reset: "滚动窗口", teamSharing: "member_owned" },
  { id: "bailian", name: "阿里百炼", tier: "A", capability: "文本 / 多模态", quotaShape: "documented", status: "available", reviewedAt: "2026-08-26", reset: "官方账单周期", teamSharing: "organization_authorized" },
  { id: "bigmodel", name: "智谱 BigModel", tier: "A", capability: "文本 / 工具", quotaShape: "documented", status: "available", reviewedAt: "2026-08-26", reset: "官方账单周期", teamSharing: "member_owned" },
  { id: "siliconflow", name: "SiliconFlow", tier: "A", capability: "文本 / 多模态", quotaShape: "documented", status: "review", reviewedAt: "2026-08-26", reset: "以控制台为准", teamSharing: "member_owned" },
  { id: "bai", name: "B.AI", tier: "A", capability: "活动模型", quotaShape: "promo", status: "review", reviewedAt: "2026-08-26", reset: "活动动态复核", teamSharing: "member_owned" },
  { id: "github-models", name: "GitHub Models", tier: "tombstone", capability: "已退役", quotaShape: "rate_only", status: "retired", reviewedAt: "2026-08-26", reset: "不适用", teamSharing: "blocked" },
];

export const receiptFixtures: Receipt[] = [
  { id: "req_mock_01", ownerId: "user_demo", title: "代码解释", status: "success", protocol: "responses", provider: "Groq", tokens: 1840, cost: 0, fallbackChain: ["Groq"], rateLimit: "remaining: 29", cache: "miss", counterfactualPaidCost: null, createdAt: "2026-08-26 20:48:12" },
  { id: "req_mock_02", ownerId: "user_demo", title: "视觉能力检查", status: "success", protocol: "messages", provider: "Gemini API", tokens: 906, cost: 0, fallbackChain: ["Groq: capability_filtered", "Gemini API"], rateLimit: "remaining: unknown", cache: "bypass", counterfactualPaidCost: null, createdAt: "2026-08-26 20:41:03" },
  { id: "req_mock_03", ownerId: "user_demo", title: "免费容量耗尽", status: "blocked", protocol: "chat", provider: null, tokens: 0, cost: 0, fallbackChain: ["Groq: rate_limited", "Gemini API: exhausted"], rateLimit: "retry-after: 18", cache: "miss", counterfactualPaidCost: null, createdAt: "2026-08-26 20:32:55" },
  { id: "req_other_01", ownerId: "another_user", title: "不可见的其他成员回执", status: "success", protocol: "responses", provider: "Groq", tokens: 320, cost: 0, fallbackChain: ["Groq"], rateLimit: "remaining: 8", cache: "hit", counterfactualPaidCost: null, createdAt: "2026-08-26 20:25:10" },
];

export const memberFixtures: TeamMember[] = [
  { id: "user_demo", name: "林先生", role: "owner", credentialOwnership: "member_owned", connections: 2 },
  { id: "member_02", name: "陈研", role: "member", credentialOwnership: "member_owned", connections: 1 },
  { id: "member_03", name: "周工", role: "member", credentialOwnership: "organization_authorized", connections: 1 },
];

export const adminFixture: AdminSnapshot = {
  tenants: 3,
  members: 8,
  relayKeys: 11,
  registryEntries: 26,
  openIncidents: 1,
  scoutProposals: 3,
  releaseGatesPassed: 5,
  releaseGatesTotal: 9,
};

export function routeFixture(capability: string): RouteEvaluation {
  const visual = capability === "vision";
  return {
    requestId: `route_mock_${capability}`,
    maxCost: 0,
    capability,
    selected: visual ? "Gemini API" : "Groq",
    candidates: [
      { provider: "Groq", model: "fast-text", accepted: !visual, score: visual ? undefined : 93, reason: visual ? "缺少视觉能力，硬过滤" : "Tier 0、低延迟、额度可用", state: visual ? "filtered" : "selected" },
      { provider: "Gemini API", model: "vision-fast", accepted: true, score: visual ? 91 : 84, reason: visual ? "视觉能力匹配，额度可用" : "Tier 0、能力匹配", state: visual ? "selected" : "scored" },
      { provider: "Platform Pool", model: "paid-fallback", accepted: false, reason: "max_cost=0；Release 0 平台池锁定", state: "filtered" },
      { provider: "Consumer Subscription", model: "codex-login", accepted: false, reason: "消费者订阅禁止池化或团队共享", state: "filtered" },
    ],
  };
}
