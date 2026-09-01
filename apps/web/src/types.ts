export type Role = "owner" | "admin" | "member" | "platform_ops";
export type Availability = "live" | "mock" | "unavailable";
export type ScenarioId = "chat" | "code" | "longform" | "vision" | "image" | "asr" | "embedding" | "rerank";

export interface CatalogEntry {
  provider_id: string;
  model_id: string;
  display_name: string;
  input_modalities: string[];
  output_modalities: string[];
  dimension: string;
  context_window?: number;
  max_output?: number;
  tool_calling: boolean;
  json_schema_strict: boolean;
  streaming: boolean;
  quota_type: "measured" | "documented" | "rate_only" | "promo" | "unknown";
  lifecycle: string;
  training_data_use: "no" | "yes" | "unknown";
  commercial_scope: string;
  pooling_allowed: boolean;
  availability: Availability;
}

export interface TenantRecord {
  id: string;
  name: string;
  status: "active" | "disabled";
  version: number;
  member_count?: number;
  allowed_domain?: string | null;
}

export interface TenantMember {
  tenant_id: string;
  user_id: string;
  display_name?: string;
  email?: string;
  role: Role;
  status: "invited" | "active" | "disabled" | "removed";
  mfa_required?: boolean;
  mfa_status?: string;
  version: number;
}

export interface TenantInvitation {
  id: string;
  tenant_id: string;
  email: string;
  role: Exclude<Role, "platform_ops">;
  status: "pending" | "accepted" | "revoked" | "expired";
  expires_at: string;
}

export interface PolicyReason { code: string; message: string }
export interface PolicyCandidate {
  id: string;
  provider_id: string;
  model: string;
  eligible: boolean;
  score: number | null;
  score_breakdown: Record<string, number | string>;
  reasons: PolicyReason[];
  latency_ms: number | null;
  quota: { dimension: string; remaining: number; reserved: number; confidence: string } | null;
  training_data_use: string;
  cost_mode: string;
}

export interface PolicyEvaluation {
  request_id: string;
  scenario: ScenarioId;
  model_alias: string;
  selected: { id: string; provider_id: string; model: string } | null;
  candidates: PolicyCandidate[];
  fallback_chain: string[];
  error: { code: string; message: string; retryable: boolean } | null;
  source: "policy_engine" | "catalog_precheck";
}

export interface RuntimeReceipt {
  request_id: string;
  status: string;
  model_alias: string;
  selected_provider?: string;
  selected_model?: string;
  attempts: Array<Record<string, unknown>>;
  usage: Record<string, unknown>;
  cost_microunits: number;
  counterfactual_paid_cost?: { microunits?: number; amount_microunits?: number };
  cache?: Record<string, unknown>;
  created_at: string;
}

export interface CopilotReply {
  reply: string;
  tool: string;
  action: { type: "navigate"; view: string; label: string } | null;
  proposal: { id: string; title: string; summary: string; requires_confirmation: true; executable: false } | null;
}

export interface ApiClient {
  getCatalog(): Promise<{ source: string; data: CatalogEntry[] }>;
  listConnections(): Promise<{ data: Array<Record<string, unknown>> }>;
  createConnection(input: Record<string, string>): Promise<Record<string, unknown>>;
  evaluatePolicy(scenario: ScenarioId): Promise<PolicyEvaluation>;
  listReceipts(): Promise<{ data: RuntimeReceipt[] }>;
  chat(message: string, scenario: ScenarioId): Promise<CopilotReply>;
  confirmProposal(id: string): Promise<{ confirmed: boolean; executed: false; reason: string }>;
  listTenants(): Promise<{ data?: TenantRecord[]; tenants?: TenantRecord[] }>;
  createTenant(input: Record<string, unknown>): Promise<Record<string, unknown>>;
  updateTenant(tenantId: string, input: Record<string, unknown>): Promise<Record<string, unknown>>;
  listTenantMembers(tenantId: string): Promise<{ data?: TenantMember[]; members?: TenantMember[] }>;
  updateTenantMember(tenantId: string, userId: string, input: Record<string, unknown>): Promise<Record<string, unknown>>;
  removeTenantMember(tenantId: string, userId: string, input: Record<string, unknown>): Promise<void | Record<string, unknown>>;
  listTenantInvitations(tenantId: string): Promise<{ data?: TenantInvitation[]; invitations?: TenantInvitation[] }>;
  createTenantInvitation(tenantId: string, input: Record<string, unknown>): Promise<Record<string, unknown>>;
  revokeTenantInvitation(tenantId: string, invitationId: string, input: Record<string, unknown>): Promise<void | Record<string, unknown>>;
}
