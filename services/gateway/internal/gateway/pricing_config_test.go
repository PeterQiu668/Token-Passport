package gateway

import "testing"

func TestCounterfactualPricingRequiresCompleteVersionedRates(t *testing.T) {
	t.Setenv("TP_INTERNAL_SERVICE_TOKEN", "internal-test-token")
	t.Setenv("GATEWAY_RATE_LIMIT_ENABLED", "false")
	t.Setenv("TP_COUNTERFACTUAL_PRICING_VERSION", "reference-2026-08")
	if _, err := ConfigFromEnv(); err == nil {
		t.Fatal("partial counterfactual pricing was accepted")
	}

	t.Setenv("TP_COUNTERFACTUAL_INPUT_MICROUNITS_PER_MILLION", "2000000")
	t.Setenv("TP_COUNTERFACTUAL_OUTPUT_MICROUNITS_PER_MILLION", "4000000")
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatalf("complete pricing rejected: %v", err)
	}
	if cfg.CounterfactualPricingVersion != "reference-2026-08" || cfg.CounterfactualOutputMicrounitsPerMillion != 4_000_000 {
		t.Fatalf("pricing config=%+v", cfg)
	}
}
