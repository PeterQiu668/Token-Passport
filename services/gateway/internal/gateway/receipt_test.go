package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func TestReceiptComputesVersionedCounterfactualAndEvidenceFields(t *testing.T) {
	var stored map[string]any
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != receiptsPath {
			t.Fatalf("path=%s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&stored); err != nil {
			t.Fatalf("decode receipt: %v", err)
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer control.Close()

	client := &internalClient{
		httpClient: control.Client(), controlURL: control.URL, internalToken: "internal",
		counterfactualPricingVersion: "reference-2026-08", counterfactualInputRate: 2_000_000, counterfactualOutputRate: 4_000_000,
	}
	request := canonical.Request{RequestID: "req_receipt", TenantID: "tenant-a", UserID: "user-a", ModelAlias: "smart-auto"}
	route := RouteDecision{RouteID: "route-a", ProviderID: "mock-free", ConnectionID: "connection-a", Model: "mock-free-chat"}
	collected := &collectedResponse{usage: &canonical.Usage{InputTokens: 1_000, OutputTokens: 500, CacheReadTokens: 250, Confidence: "measured"}}
	if pErr := client.putReceipt(context.Background(), request, route, collected, "succeeded", ""); pErr != nil {
		t.Fatalf("put receipt: %+v", pErr)
	}

	counterfactual, ok := stored["counterfactual_paid_cost"].(map[string]any)
	if !ok || counterfactual["pricing_version"] != "reference-2026-08" || counterfactual["microunits"] != float64(4_000) {
		t.Fatalf("counterfactual=%+v", stored["counterfactual_paid_cost"])
	}
	cache, ok := stored["cache"].(map[string]any)
	if !ok || cache["status"] != "provider" || cache["read_tokens"] != float64(250) {
		t.Fatalf("cache=%+v", stored["cache"])
	}
	rate, ok := stored["rate_limit"].(map[string]any)
	if !ok || rate["status"] != "not_reported" {
		t.Fatalf("rate_limit=%+v", stored["rate_limit"])
	}
}

func TestCounterfactualFailsClosedWithoutPricingReference(t *testing.T) {
	result := (&internalClient{}).counterfactualPaidCost(&collectedResponse{usage: &canonical.Usage{InputTokens: 1}})
	if result["status"] != "unavailable" || result["reason"] != "pricing_reference_not_configured" {
		t.Fatalf("result=%+v", result)
	}
}
