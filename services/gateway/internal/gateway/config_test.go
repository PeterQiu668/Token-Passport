package gateway

import "testing"

func TestDevelopmentOnlyFeaturesFailClosedOutsideDevelopment(t *testing.T) {
	t.Setenv("TP_INTERNAL_SERVICE_TOKEN", "internal-test-token")
	t.Setenv("PASSPORT_ENV", "production")
	t.Setenv("GATEWAY_DEV_FAULTS_ENABLED", "true")
	t.Setenv("GATEWAY_DEV_FAULT_TOKEN", gatewayFaultToken)
	if _, err := ConfigFromEnv(); err == nil {
		t.Fatal("fault injection was enabled outside development")
	}

	t.Setenv("GATEWAY_DEV_FAULTS_ENABLED", "false")
	t.Setenv("GATEWAY_DEV_MOCK_CAPABILITIES_ENABLED", "true")
	t.Setenv("PASSPORT_MOCK_PROVIDER_URL", "http://mock-provider:8090")
	t.Setenv("GATEWAY_MOCK_SCENARIO_TOKEN", gatewayFaultToken)
	if _, err := ConfigFromEnv(); err == nil {
		t.Fatal("strict mock capabilities were enabled outside development")
	}
}

func TestDevelopmentFeaturesRequireLongTokensAndExplicitHTTPMock(t *testing.T) {
	t.Setenv("TP_INTERNAL_SERVICE_TOKEN", "internal-test-token")
	t.Setenv("PASSPORT_ENV", "development")
	t.Setenv("GATEWAY_DEV_FAULTS_ENABLED", "true")
	t.Setenv("GATEWAY_DEV_FAULT_TOKEN", gatewayFaultToken)
	t.Setenv("GATEWAY_DEV_MOCK_CAPABILITIES_ENABLED", "true")
	t.Setenv("PASSPORT_MOCK_PROVIDER_URL", "http://mock-provider:8090")
	t.Setenv("GATEWAY_MOCK_SCENARIO_TOKEN", gatewayFaultToken)
	if _, err := ConfigFromEnv(); err != nil {
		t.Fatalf("valid development gates rejected: %v", err)
	}

	t.Setenv("GATEWAY_MOCK_SCENARIO_TOKEN", "short")
	if _, err := ConfigFromEnv(); err == nil {
		t.Fatal("short mock scenario token was accepted")
	}
}
