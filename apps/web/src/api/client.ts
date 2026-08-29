export function createApiClient(request) {
  return Object.freeze({
    getCatalog: () => request("/api/catalog"),
    listConnections: () => request("/api/connections"),
    createConnection: (input) => request("/api/connections", { method: "POST", body: JSON.stringify(input) }),
    evaluatePolicy: (scenario) => request("/api/policies/evaluate", { method: "POST", body: JSON.stringify({ scenario }) }),
    listReceipts: () => request("/api/receipts"),
    chat: (message, scenario) => request("/api/copilot/chat", { method: "POST", body: JSON.stringify({ message, scenario }) }),
    confirmProposal: (id) => request(`/api/copilot/proposals/${encodeURIComponent(id)}/confirm`, { method: "POST", body: "{}" }),
  });
}