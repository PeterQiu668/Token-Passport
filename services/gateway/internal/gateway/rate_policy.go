package gateway

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
)

const (
	rateLimitedCode        = "RATE_LIMITED"
	concurrencyLimitedCode = "CONCURRENCY_LIMITED"
	requestTooLargeCode    = "REQUEST_TOO_LARGE"
)

type RateLimitPolicy struct {
	ID            string  `json:"id"`
	TenantID      string  `json:"tenant_id"`
	Scope         string  `json:"scope"`
	ScopeID       *string `json:"scope_id,omitempty"`
	Metric        string  `json:"metric"`
	Limit         int64   `json:"limit"`
	WindowSeconds int64   `json:"window_seconds"`
	Burst         int64   `json:"burst,omitempty"`
	Enabled       bool    `json:"enabled"`
	Version       int64   `json:"version,omitempty"`
}

type limitSubject struct {
	TenantID     string
	UserID       string
	RelayKey     string
	IP           string
	Alias        string
	Connection   string
	RequestBytes int64
	Stream       bool
}

type limitDecision struct {
	Allowed      bool
	Policy       RateLimitPolicy
	Current      int64
	Remaining    int64
	RetryAfterMS int64
	Reason       string
	Evaluated    []string
}

type keyedPolicy struct {
	Policy RateLimitPolicy
	Key    string
	Amount int64
}

func defaultRateLimitPolicies() []RateLimitPolicy {
	policies := []RateLimitPolicy{
		{ID: "default-tenant-rpm", TenantID: "*", Scope: "tenant", Metric: "requests", Limit: 1200, WindowSeconds: 60, Enabled: true, Version: 1},
		{ID: "default-user-rpm", TenantID: "*", Scope: "user", Metric: "requests", Limit: 300, WindowSeconds: 60, Enabled: true, Version: 1},
		{ID: "default-relay-rpm", TenantID: "*", Scope: "relay_key", Metric: "requests", Limit: 300, WindowSeconds: 60, Enabled: true, Version: 1},
		{ID: "default-ip-rpm", TenantID: "*", Scope: "ip", Metric: "requests", Limit: 600, WindowSeconds: 60, Enabled: true, Version: 1},
		{ID: "default-alias-rpm", TenantID: "*", Scope: "alias", Metric: "requests", Limit: 600, WindowSeconds: 60, Enabled: true, Version: 1},
		{ID: "default-connection-rpm", TenantID: "*", Scope: "connection", Metric: "requests", Limit: 600, WindowSeconds: 60, Enabled: true, Version: 1},
		{ID: "default-tenant-concurrent", TenantID: "*", Scope: "tenant", Metric: "concurrent", Limit: 64, WindowSeconds: 60, Enabled: true, Version: 1},
		{ID: "default-tenant-sse", TenantID: "*", Scope: "tenant", Metric: "sse_concurrent", Limit: 32, WindowSeconds: 60, Enabled: true, Version: 1},
		{ID: "default-connection-concurrent", TenantID: "*", Scope: "connection", Metric: "concurrent", Limit: 16, WindowSeconds: 60, Enabled: true, Version: 1},
		{ID: "default-connection-sse", TenantID: "*", Scope: "connection", Metric: "sse_concurrent", Limit: 8, WindowSeconds: 60, Enabled: true, Version: 1},
	}
	return policies
}

func validateRateLimitPolicies(policies []RateLimitPolicy) error {
	validScope := map[string]bool{"tenant": true, "user": true, "relay_key": true, "ip": true, "alias": true, "connection": true}
	validMetric := map[string]bool{"requests": true, "concurrent": true, "sse_concurrent": true, "request_bytes": true}
	ids := make(map[string]struct{}, len(policies))
	for _, policy := range policies {
		if strings.TrimSpace(policy.ID) == "" || len(policy.ID) > 128 {
			return fmt.Errorf("rate limit policy id must contain 1-128 characters")
		}
		if _, exists := ids[policy.ID]; exists {
			return fmt.Errorf("duplicate rate limit policy id %q", policy.ID)
		}
		ids[policy.ID] = struct{}{}
		if strings.TrimSpace(policy.TenantID) == "" || !validScope[policy.Scope] || !validMetric[policy.Metric] {
			return fmt.Errorf("rate limit policy %q has an invalid tenant, scope, or metric", policy.ID)
		}
		if policy.Limit < 1 || policy.WindowSeconds < 1 || policy.WindowSeconds > 86400 || policy.Burst < 0 {
			return fmt.Errorf("rate limit policy %q has an invalid limit, window, or burst", policy.ID)
		}
		if policy.ScopeID != nil && len(*policy.ScopeID) > 256 {
			return fmt.Errorf("rate limit policy %q scope_id is too long", policy.ID)
		}
	}
	return nil
}

func (l *redisLimiter) matching(subject limitSubject, scopes map[string]bool, metrics map[string]bool) []keyedPolicy {
	effective := make(map[string]keyedPolicy)
	for _, policy := range l.policies {
		if !policy.Enabled || (policy.TenantID != "*" && policy.TenantID != subject.TenantID) || !scopes[policy.Scope] || !metrics[policy.Metric] {
			continue
		}
		scopeValue := subject.scopeValue(policy.Scope)
		if scopeValue == "" || policy.ScopeID != nil && *policy.ScopeID != scopeValue {
			continue
		}
		amount := int64(1)
		if policy.Metric == "request_bytes" {
			amount = subject.RequestBytes
			if amount < 1 {
				amount = 1
			}
		}
		key := l.rateKey(subject.TenantID, policy, scopeValue)
		candidate := keyedPolicy{Policy: policy, Key: key, Amount: amount}
		if current, ok := effective[key]; !ok || stricterPolicy(policy, current.Policy) {
			effective[key] = candidate
		}
	}
	result := make([]keyedPolicy, 0, len(effective))
	for _, policy := range effective {
		result = append(result, policy)
	}
	sort.Slice(result, func(i, j int) bool {
		left, right := result[i].Policy, result[j].Policy
		leftRate := float64(left.Limit+left.Burst) / float64(left.WindowSeconds)
		rightRate := float64(right.Limit+right.Burst) / float64(right.WindowSeconds)
		if leftRate == rightRate {
			return left.ID < right.ID
		}
		return leftRate < rightRate
	})
	return result
}

func stricterPolicy(left, right RateLimitPolicy) bool {
	leftCapacity, rightCapacity := left.Limit+left.Burst, right.Limit+right.Burst
	leftRate := float64(leftCapacity) / float64(left.WindowSeconds)
	rightRate := float64(rightCapacity) / float64(right.WindowSeconds)
	return leftRate < rightRate || leftRate == rightRate && (leftCapacity < rightCapacity || leftCapacity == rightCapacity && left.ID < right.ID)
}

func (s limitSubject) scopeValue(scope string) string {
	switch scope {
	case "tenant":
		return s.TenantID
	case "user":
		return s.UserID
	case "relay_key":
		return s.RelayKey
	case "ip":
		return s.IP
	case "alias":
		return s.Alias
	case "connection":
		return s.Connection
	default:
		return ""
	}
}

func clientIP(r *http.Request, trustProxy bool) string {
	value := ""
	if trustProxy {
		value = strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0])
	}
	if value == "" {
		value = strings.TrimSpace(r.RemoteAddr)
		if host, _, err := net.SplitHostPort(value); err == nil {
			value = host
		}
	}
	if parsed := net.ParseIP(value); parsed != nil {
		return parsed.String()
	}
	return "unknown"
}

func (l *redisLimiter) digest(domain, value string) string {
	mac := hmac.New(sha256.New, l.digestKey)
	_, _ = mac.Write([]byte("token-passport:gateway-rate:v1:" + domain + "\x00" + value))
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

func safeSegment(value string) string {
	if value == "" {
		return "_"
	}
	for _, char := range value {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '-' || char == '_' {
			continue
		}
		sum := sha256.Sum256([]byte(value))
		return "h_" + hex.EncodeToString(sum[:8])
	}
	return value
}

func (l *redisLimiter) rateKey(tenantID string, policy RateLimitPolicy, scopeValue string) string {
	return fmt.Sprintf("tp:%s:limit:v1:%s:%s:%s:%s:%d", safeSegment(l.environment), safeSegment(tenantID), policy.Scope, l.digest(policy.Scope, scopeValue), policy.Metric, policy.WindowSeconds)
}

func (l *redisLimiter) concurrencyKey(tenantID, scope, scopeValue string) string {
	return fmt.Sprintf("tp:%s:concurrency:v2:%s:%s:%s", safeSegment(l.environment), safeSegment(tenantID), scope, l.digest(scope, scopeValue))
}
