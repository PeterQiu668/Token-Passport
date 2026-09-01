package gateway

import (
	"encoding/base64"
	"testing"
)

func TestRateLimitConfigurationRequiresRedisAndDomainKey(t *testing.T) {
	t.Setenv("TP_INTERNAL_SERVICE_TOKEN", "internal-test-token")
	t.Setenv("PASSPORT_ENV", "production")
	t.Setenv("GATEWAY_RATE_LIMIT_ENABLED", "true")
	t.Setenv("PASSPORT_REDIS_ADDR", "127.0.0.1:6379")
	t.Setenv("TP_RELAY_KEY_PEPPER_B64", base64.StdEncoding.EncodeToString([]byte("01234567890123456789012345678901")))
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatalf("valid rate limit config rejected: %v", err)
	}
	if !cfg.RateLimitEnabled || len(cfg.RateLimitPolicies) < 10 || cfg.GlobalConcurrencyLimit < 1 {
		t.Fatalf("rate limit defaults incomplete: %#v", cfg)
	}

	t.Setenv("TP_RELAY_KEY_PEPPER_B64", "not-base64")
	if _, err := ConfigFromEnv(); err == nil {
		t.Fatal("invalid digest key was accepted")
	}
}

func TestRateLimitPolicyContractValidation(t *testing.T) {
	valid := RateLimitPolicy{ID: "tenant-rpm", TenantID: "tenant-a", Scope: "tenant", Metric: "requests", Limit: 1, WindowSeconds: 60, Enabled: true}
	if err := validateRateLimitPolicies([]RateLimitPolicy{valid}); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
	invalid := valid
	invalid.Metric = "made_up"
	if err := validateRateLimitPolicies([]RateLimitPolicy{invalid}); err == nil {
		t.Fatal("unknown policy metric was accepted")
	}
}
