package canonical

import "testing"

func TestRelease0PolicyRejectsPaidFallback(t *testing.T) {
	r := Request{RequestID: "r_12345678", TenantID: "t", UserID: "u", IngressProtocol: ProtocolOpenAIResponses, ModelAlias: "smart-auto", Blocks: []Block{{Role: "user", Type: BlockText, Text: "hello"}}, Policy: Release0Policy()}
	if err := r.ValidateRelease0(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	r.Policy.MaxCostMicrounits = 1
	if err := r.ValidateRelease0(); err == nil {
		t.Fatal("paid fallback was not rejected")
	}
}

func TestStrictToolCallRequiresIdentity(t *testing.T) {
	r := Request{RequestID: "r_12345678", TenantID: "t", UserID: "u", ModelAlias: "smart-auto", Blocks: []Block{{Role: "assistant", Type: BlockToolCall, ToolName: "lookup", Arguments: map[string]any{}}}, Policy: Release0Policy()}
	if err := r.ValidateRelease0(); err == nil {
		t.Fatal("incomplete tool call was not rejected")
	}
}
