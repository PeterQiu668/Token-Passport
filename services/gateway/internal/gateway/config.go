package gateway

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	ListenAddress                            string
	ControlURL                               string
	PolicyURL                                string
	TransportURL                             string
	InternalToken                            string
	RequestLimit                             int64
	RequestTimeout                           time.Duration
	Environment                              string
	DevFaultsEnabled                         bool
	DevFaultToken                            string
	DevMockCapabilities                      bool
	MockProviderURL                          string
	MockScenarioToken                        string
	CounterfactualPricingVersion             string
	CounterfactualInputMicrounitsPerMillion  int64
	CounterfactualOutputMicrounitsPerMillion int64
	RateLimitEnabled                         bool
	RedisAddress                             string
	RedisPassword                            string
	RateLimitDigestKey                       []byte
	RateLimitPolicies                        []RateLimitPolicy
	RedisOperationTimeout                    time.Duration
	ConcurrencyLeaseDuration                 time.Duration
	GlobalConcurrencyLimit                   int64
	TrustProxyHeaders                        bool
}

func ConfigFromEnv() (Config, error) {
	cfg := Config{
		ListenAddress:            envOr("GATEWAY_LISTEN_ADDRESS", ":8080"),
		ControlURL:               strings.TrimRight(envOr("CONTROL_API_URL", "http://control-api:8081"), "/"),
		PolicyURL:                strings.TrimRight(envOr("POLICY_API_URL", "http://policy:8082"), "/"),
		TransportURL:             strings.TrimRight(envOr("TRANSPORT_API_URL", "http://transport-adapter:8083"), "/"),
		InternalToken:            strings.TrimSpace(os.Getenv("TP_INTERNAL_SERVICE_TOKEN")),
		RequestLimit:             10 << 20,
		RequestTimeout:           35 * time.Second,
		Environment:              strings.ToLower(envOr("PASSPORT_ENV", "production")),
		DevFaultsEnabled:         boolEnv("GATEWAY_DEV_FAULTS_ENABLED", false),
		DevFaultToken:            strings.TrimSpace(os.Getenv("GATEWAY_DEV_FAULT_TOKEN")),
		DevMockCapabilities:      boolEnv("GATEWAY_DEV_MOCK_CAPABILITIES_ENABLED", false),
		MockProviderURL:          strings.TrimRight(strings.TrimSpace(os.Getenv("PASSPORT_MOCK_PROVIDER_URL")), "/"),
		MockScenarioToken:        strings.TrimSpace(os.Getenv("GATEWAY_MOCK_SCENARIO_TOKEN")),
		RedisAddress:             strings.TrimSpace(os.Getenv("PASSPORT_REDIS_ADDR")),
		RedisPassword:            os.Getenv("PASSPORT_REDIS_PASSWORD"),
		RedisOperationTimeout:    750 * time.Millisecond,
		ConcurrencyLeaseDuration: 45 * time.Second,
		GlobalConcurrencyLimit:   256,
		TrustProxyHeaders:        boolEnv("GATEWAY_TRUST_PROXY_HEADERS", false),
	}
	cfg.RateLimitEnabled = boolEnv("GATEWAY_RATE_LIMIT_ENABLED", cfg.Environment != "development" || cfg.RedisAddress != "")
	if cfg.InternalToken == "" {
		return Config{}, fmt.Errorf("TP_INTERNAL_SERVICE_TOKEN is required")
	}

	if raw := os.Getenv("GATEWAY_REQUEST_LIMIT_BYTES"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 1024 {
			return Config{}, fmt.Errorf("GATEWAY_REQUEST_LIMIT_BYTES must be an integer of at least 1024")
		}
		cfg.RequestLimit = value
	}
	if raw := os.Getenv("GATEWAY_REQUEST_TIMEOUT"); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil || value <= 0 {
			return Config{}, fmt.Errorf("GATEWAY_REQUEST_TIMEOUT must be a positive duration")
		}
		cfg.RequestTimeout = value
	}
	if raw := os.Getenv("GATEWAY_REDIS_OPERATION_TIMEOUT"); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil || value <= 0 || value > 5*time.Second {
			return Config{}, fmt.Errorf("GATEWAY_REDIS_OPERATION_TIMEOUT must be between 1ns and 5s")
		}
		cfg.RedisOperationTimeout = value
	}
	if raw := os.Getenv("GATEWAY_CONCURRENCY_LEASE_DURATION"); raw != "" {
		value, err := time.ParseDuration(raw)
		if err != nil || value < 3*time.Second {
			return Config{}, fmt.Errorf("GATEWAY_CONCURRENCY_LEASE_DURATION must be at least 3s")
		}
		cfg.ConcurrencyLeaseDuration = value
	}
	if raw := os.Getenv("GATEWAY_GLOBAL_CONCURRENCY_LIMIT"); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 1 {
			return Config{}, fmt.Errorf("GATEWAY_GLOBAL_CONCURRENCY_LIMIT must be a positive integer")
		}
		cfg.GlobalConcurrencyLimit = value
	}
	if cfg.RateLimitEnabled {
		if cfg.RedisAddress == "" {
			return Config{}, fmt.Errorf("PASSPORT_REDIS_ADDR is required when Gateway rate limiting is enabled")
		}
		rawKey := strings.TrimSpace(os.Getenv("TP_RELAY_KEY_PEPPER_B64"))
		key, err := base64.StdEncoding.DecodeString(rawKey)
		if err != nil || len(key) < 32 {
			return Config{}, fmt.Errorf("TP_RELAY_KEY_PEPPER_B64 must decode to at least 32 bytes when Gateway rate limiting is enabled")
		}
		cfg.RateLimitDigestKey = key
		cfg.RateLimitPolicies = defaultRateLimitPolicies()
		if raw := strings.TrimSpace(os.Getenv("GATEWAY_RATE_LIMIT_POLICIES_JSON")); raw != "" {
			if err := json.Unmarshal([]byte(raw), &cfg.RateLimitPolicies); err != nil {
				return Config{}, fmt.Errorf("GATEWAY_RATE_LIMIT_POLICIES_JSON is invalid: %w", err)
			}
		}
		if err := validateRateLimitPolicies(cfg.RateLimitPolicies); err != nil {
			return Config{}, err
		}
	}

	pricingVersion := strings.TrimSpace(os.Getenv("TP_COUNTERFACTUAL_PRICING_VERSION"))
	inputRateRaw := strings.TrimSpace(os.Getenv("TP_COUNTERFACTUAL_INPUT_MICROUNITS_PER_MILLION"))
	outputRateRaw := strings.TrimSpace(os.Getenv("TP_COUNTERFACTUAL_OUTPUT_MICROUNITS_PER_MILLION"))
	if pricingVersion != "" || inputRateRaw != "" || outputRateRaw != "" {
		inputRate, inputErr := strconv.ParseInt(inputRateRaw, 10, 64)
		outputRate, outputErr := strconv.ParseInt(outputRateRaw, 10, 64)
		if pricingVersion == "" || inputErr != nil || outputErr != nil || inputRate <= 0 || outputRate <= 0 {
			return Config{}, fmt.Errorf("counterfactual pricing requires a version and positive input/output microunit rates per million tokens")
		}
		cfg.CounterfactualPricingVersion = pricingVersion
		cfg.CounterfactualInputMicrounitsPerMillion = inputRate
		cfg.CounterfactualOutputMicrounitsPerMillion = outputRate
	}

	for name, value := range map[string]string{
		"CONTROL_API_URL":   cfg.ControlURL,
		"POLICY_API_URL":    cfg.PolicyURL,
		"TRANSPORT_API_URL": cfg.TransportURL,
	} {
		if !strings.HasPrefix(value, "http://") && !strings.HasPrefix(value, "https://") {
			return Config{}, fmt.Errorf("%s must use http or https", name)
		}
	}
	if cfg.DevFaultsEnabled {
		if cfg.Environment != "development" || len(cfg.DevFaultToken) < 24 {
			return Config{}, fmt.Errorf("development fault injection requires PASSPORT_ENV=development and a 24+ character GATEWAY_DEV_FAULT_TOKEN")
		}
	}
	if cfg.DevMockCapabilities {
		parsed, err := url.Parse(cfg.MockProviderURL)
		if cfg.Environment != "development" || err != nil || parsed.Scheme != "http" || parsed.Host == "" || len(cfg.MockScenarioToken) < 24 {
			return Config{}, fmt.Errorf("development mock capabilities require PASSPORT_ENV=development, an http PASSPORT_MOCK_PROVIDER_URL, and a 24+ character GATEWAY_MOCK_SCENARIO_TOKEN")
		}
	}
	return cfg, nil
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func boolEnv(name string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback
	}
	return value
}
