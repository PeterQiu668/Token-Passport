package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr                  string
	Environment               string
	AllowedProviderHosts      []string
	ControlAPIURL             string
	InternalAuthToken         string
	DevMockGrantsEnabled      bool
	DevGrantAdminToken        string
	DevMockScenariosEnabled   bool
	MockScenarioToken         string
	MockProviderURL           string
	AllowInsecureProviderHTTP bool
	ConnectTimeout            time.Duration
	ResponseHeaderTimeout     time.Duration
	RequestTimeout            time.Duration
	MaxGrantTTL               time.Duration
}

func loadConfig() (Config, error) {
	cfg := Config{
		HTTPAddr:              envOr("HTTP_ADDR", ":8082"),
		Environment:           strings.ToLower(envOr("PASSPORT_ENV", "production")),
		ControlAPIURL:         strings.TrimRight(os.Getenv("CONTROL_API_URL"), "/"),
		InternalAuthToken:     os.Getenv("INTERNAL_AUTH_TOKEN"),
		DevGrantAdminToken:    os.Getenv("DEV_GRANT_ADMIN_TOKEN"),
		MockScenarioToken:     os.Getenv("MOCK_SCENARIO_TOKEN"),
		MockProviderURL:       strings.TrimRight(os.Getenv("MOCK_PROVIDER_URL"), "/"),
		ConnectTimeout:        durationEnv("PROVIDER_CONNECT_TIMEOUT", 5*time.Second),
		ResponseHeaderTimeout: durationEnv("PROVIDER_RESPONSE_HEADER_TIMEOUT", 30*time.Second),
		RequestTimeout:        durationEnv("PROVIDER_REQUEST_TIMEOUT", 120*time.Second),
		MaxGrantTTL:           durationEnv("CREDENTIAL_GRANT_MAX_TTL", 30*time.Second),
	}
	cfg.DevMockGrantsEnabled = boolEnv("DEV_MOCK_GRANTS_ENABLED", false)
	cfg.DevMockScenariosEnabled = boolEnv("DEV_MOCK_SCENARIOS_ENABLED", false)
	cfg.AllowInsecureProviderHTTP = boolEnv("ALLOW_INSECURE_PROVIDER_HTTP", cfg.Environment == "development")

	for _, raw := range strings.Split(os.Getenv("ALLOWED_PROVIDER_HOSTS"), ",") {
		if host := strings.TrimSpace(raw); host != "" {
			cfg.AllowedProviderHosts = append(cfg.AllowedProviderHosts, host)
		}
	}
	if len(cfg.AllowedProviderHosts) == 0 {
		return Config{}, fmt.Errorf("ALLOWED_PROVIDER_HOSTS is required")
	}
	if cfg.ControlAPIURL == "" && !cfg.DevMockGrantsEnabled {
		return Config{}, fmt.Errorf("CONTROL_API_URL is required unless the development grant store is explicitly enabled")
	}
	if cfg.DevMockGrantsEnabled {
		if cfg.Environment != "development" {
			return Config{}, fmt.Errorf("development grant store is forbidden outside development")
		}
		if len(cfg.DevGrantAdminToken) < 24 {
			return Config{}, fmt.Errorf("DEV_GRANT_ADMIN_TOKEN must contain at least 24 characters")
		}
	}
	if cfg.DevMockScenariosEnabled {
		if cfg.Environment != "development" || cfg.MockProviderURL == "" || len(cfg.MockScenarioToken) < 24 {
			return Config{}, fmt.Errorf("mock scenarios require development, MOCK_PROVIDER_URL, and a 24+ character MOCK_SCENARIO_TOKEN")
		}
	}
	if cfg.MaxGrantTTL <= 0 || cfg.MaxGrantTTL > 30*time.Second {
		return Config{}, fmt.Errorf("CREDENTIAL_GRANT_MAX_TTL must be between 1ns and 30s")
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
	parsed, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback
	}
	return parsed
}

func durationEnv(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed
}
