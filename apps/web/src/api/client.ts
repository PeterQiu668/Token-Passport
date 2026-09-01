export function createApiClient(request) {
  const tenantPath = (tenantId, suffix = "") => "/api/tenants/" + encodeURIComponent(tenantId) + suffix;
  return Object.freeze({
    getCatalog: () => request("/api/catalog"),
    listConnections: () => request("/api/connections"),
    createConnection: (input) => request("/api/connections", { method: "POST", body: JSON.stringify(input) }),
    evaluatePolicy: (scenario) => request("/api/policies/evaluate", { method: "POST", body: JSON.stringify({ scenario }) }),
    listReceipts: () => request("/api/receipts"),
    chat: (message, scenario) => request("/api/copilot/chat", { method: "POST", body: JSON.stringify({ message, scenario }) }),
    confirmProposal: (id) => request(`/api/copilot/proposals/${encodeURIComponent(id)}/confirm`, { method: "POST", body: "{}" }),
    listTenants: () => request("/api/tenants"),
    createTenant: (input) => request("/api/tenants", { method: "POST", body: JSON.stringify(input) }),
    updateTenant: (tenantId, input) => request(tenantPath(tenantId), { method: "PATCH", body: JSON.stringify(input) }),
    listTenantMembers: (tenantId) => request(tenantPath(tenantId, "/members")),
    updateTenantMember: (tenantId, userId, input) => request(tenantPath(tenantId, "/members/" + encodeURIComponent(userId)), { method: "PATCH", body: JSON.stringify(input) }),
    removeTenantMember: (tenantId, userId, input) => request(tenantPath(tenantId, "/members/" + encodeURIComponent(userId)), { method: "DELETE", body: JSON.stringify(input) }),
    listTenantInvitations: (tenantId) => request(tenantPath(tenantId, "/invitations")),
    createTenantInvitation: (tenantId, input) => request(tenantPath(tenantId, "/invitations"), { method: "POST", body: JSON.stringify(input) }),
    revokeTenantInvitation: (tenantId, invitationId, input) => request(tenantPath(tenantId, "/invitations/" + encodeURIComponent(invitationId)), { method: "DELETE", body: JSON.stringify(input) }),
  });
}
