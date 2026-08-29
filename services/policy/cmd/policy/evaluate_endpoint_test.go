package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
	policycore "github.com/workbuddy/token-passport/services/policy"
)

func TestEvaluateRouteIsReadOnlyAndExplainable(t *testing.T) {
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/routes/candidates" || r.Method != http.MethodGet {
			t.Fatalf("unexpected control call %s %s", r.Method, r.URL.Path)
		}
		candidate := policycore.Candidate{
			ID: "candidate-a", ProviderID: "mock-free", ConnectionID: "connection-a", Model: "mock-free-chat",
			TargetURL: "http://mock-provider:8090/v1/chat/completions", TenantID: "tenant-a", OwnerUserID: "user-a",
			Ownership: policycore.OwnershipUser, CredentialKind: policycore.CredentialAPIKey, PersonalOnly: true,
			Verified: true, Enabled: true, Capabilities: map[policycore.Capability]policycore.CapabilityState{
				policycore.CapabilityText: policycore.CapabilitySupported,
			},
			TrainingDataUse: policycore.TrainingNo, Region: "local", CostMode: policycore.CostGuaranteedFree,
			Quota: &policycore.Quota{Dimension: policycore.DimensionTokens, Remaining: 100_000, Confidence: policycore.ConfidenceMeasured, ValidUntil: time.Now().Add(time.Hour)},
			Rate:  policycore.RateLimitState{Known: true, Available: true}, Breaker: policycore.BreakerState{State: policycore.CircuitClosed},
			QualityPercent: 80, HealthPercent: 100, LatencyMS: 12, ContextWindow: 32_768, StabilityPercent: 95,
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []policycore.Candidate{candidate}})
	}))
	defer control.Close()

	service := &server{controlURL: control.URL, token: "internal-test-token", client: control.Client()}
	request := canonical.Request{
		RequestID: "req_evaluate", TenantID: "tenant-a", UserID: "user-a", IngressProtocol: canonical.ProtocolOpenAIResponses,
		ModelAlias: "smart-auto", Blocks: []canonical.Block{{Role: "user", Type: canonical.BlockText, Text: "catalog evaluation"}},
		Policy: canonical.Release0Policy(),
	}
	body, _ := json.Marshal(map[string]any{"request": request})
	httpRequest := httptest.NewRequest(http.MethodPost, "/internal/v1/routes/evaluate", bytes.NewReader(body))
	httpRequest.Header.Set("X-Internal-Service-Token", "internal-test-token")
	response := httptest.NewRecorder()

	service.evaluateRoute(response, httpRequest)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	var result struct {
		Selected      *policycore.Candidate            `json:"selected"`
		Evaluations   []policycore.CandidateEvaluation `json:"evaluations"`
		FallbackChain []string                         `json:"fallback_chain"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if result.Selected == nil || result.Selected.ID != "candidate-a" || len(result.Evaluations) != 1 || len(result.FallbackChain) != 1 {
		t.Fatalf("incomplete evaluation: %+v", result)
	}
}
