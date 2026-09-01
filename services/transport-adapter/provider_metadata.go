package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func providerMetadata(adapter string, headers http.Header, attempts int) ProviderMetadata {
	metadata := ProviderMetadata{
		Adapter:              adapter,
		Attempts:             attempts,
		RequestIDFingerprint: providerRequestIDFingerprint(adapter, headers),
	}
	rate := parseProviderRateLimit(adapter, headers)
	if hasRateLimitData(rate) {
		metadata.RateLimit = &rate
	}
	return metadata
}

func parseProviderRateLimit(adapter string, headers http.Header) ProviderRateLimit {
	rate := ProviderRateLimit{RetryAfterMS: parseRetryAfter(headers.Get("Retry-After"))}
	prefix := "x-ratelimit-"
	if adapter == adapterAnthropicMessages {
		prefix = "anthropic-ratelimit-"
	}
	rate.RequestsLimit = parseNonNegativeHeader(headers.Get(prefix + "requests-limit"))
	rate.RequestsRemaining = parseNonNegativeHeader(headers.Get(prefix + "requests-remaining"))
	rate.RequestsReset = safeHeaderValue(headers.Get(prefix + "requests-reset"))
	rate.TokensLimit = parseNonNegativeHeader(headers.Get(prefix + "tokens-limit"))
	rate.TokensRemaining = parseNonNegativeHeader(headers.Get(prefix + "tokens-remaining"))
	rate.TokensReset = safeHeaderValue(headers.Get(prefix + "tokens-reset"))
	if adapter == adapterAnthropicMessages {
		rate.InputTokensLimit = parseNonNegativeHeader(headers.Get(prefix + "input-tokens-limit"))
		rate.InputTokensRemaining = parseNonNegativeHeader(headers.Get(prefix + "input-tokens-remaining"))
		rate.InputTokensReset = safeHeaderValue(headers.Get(prefix + "input-tokens-reset"))
		rate.OutputTokensLimit = parseNonNegativeHeader(headers.Get(prefix + "output-tokens-limit"))
		rate.OutputTokensRemaining = parseNonNegativeHeader(headers.Get(prefix + "output-tokens-remaining"))
		rate.OutputTokensReset = safeHeaderValue(headers.Get(prefix + "output-tokens-reset"))
	}
	return rate
}

func parseNonNegativeHeader(value string) *int64 {
	parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || parsed < 0 {
		return nil
	}
	return &parsed
}

func safeHeaderValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 {
		return ""
	}
	for _, character := range value {
		if unicode.IsControl(character) {
			return ""
		}
	}
	return value
}

func hasRateLimitData(rate ProviderRateLimit) bool {
	return rate.RetryAfterMS > 0 ||
		rate.RequestsLimit != nil || rate.RequestsRemaining != nil || rate.RequestsReset != "" ||
		rate.TokensLimit != nil || rate.TokensRemaining != nil || rate.TokensReset != "" ||
		rate.InputTokensLimit != nil || rate.InputTokensRemaining != nil || rate.InputTokensReset != "" ||
		rate.OutputTokensLimit != nil || rate.OutputTokensRemaining != nil || rate.OutputTokensReset != ""
}

func providerRequestIDFingerprint(adapter string, headers http.Header) string {
	requestID := headers.Get("x-request-id")
	if adapter == adapterAnthropicMessages {
		requestID = headers.Get("request-id")
	}
	return fingerprintProviderValue(requestID)
}

func fingerprintProviderValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(value))
	return "sha256:" + hex.EncodeToString(sum[:8])
}

type providerErrorPayload struct {
	Type      string `json:"type,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	Error     struct {
		Type    string `json:"type,omitempty"`
		Code    any    `json:"code,omitempty"`
		Details struct {
			ErrorCode string `json:"error_code,omitempty"`
		} `json:"details,omitempty"`
	} `json:"error,omitempty"`
}

func providerStatusErrorWithBody(requestID string, response *http.Response, body []byte, adapter string) *canonical.PassportError {
	var payload providerErrorPayload
	if len(body) > 0 {
		_ = json.Unmarshal(body, &payload)
	}
	providerType := safeProviderToken(payload.Error.Type)
	if providerType == "" {
		providerType = safeProviderToken(payload.Type)
	}
	providerCode := safeProviderToken(payload.Error.Details.ErrorCode)
	if providerCode == "" {
		if code, ok := payload.Error.Code.(string); ok {
			providerCode = safeProviderToken(code)
		}
	}
	metadata := providerMetadata(adapter, response.Header, 0)
	if metadata.RequestIDFingerprint == "" {
		metadata.RequestIDFingerprint = fingerprintProviderValue(payload.RequestID)
	}
	details := map[string]any{
		"http_status": response.StatusCode,
		"adapter":     adapter,
	}
	if providerType != "" {
		details["provider_error_type"] = providerType
	}
	if providerCode != "" {
		details["provider_error_code"] = providerCode
	}
	if metadata.RequestIDFingerprint != "" {
		details["provider_request_id_fingerprint"] = metadata.RequestIDFingerprint
	}
	if metadata.RateLimit != nil {
		details["rate_limit"] = metadata.RateLimit
	}

	retryAfter := parseRetryAfter(response.Header.Get("Retry-After"))
	switch response.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return passportErrorWithDetails(canonical.ErrProviderAuthFailed, requestID, false, 0, "provider authentication failed", details)
	case http.StatusTooManyRequests:
		retryable := providerCode != "enforced_spend_limit_reached"
		return passportErrorWithDetails(canonical.ErrProviderRateLimited, requestID, retryable, retryAfter, "provider rate limit reached", details)
	default:
		return passportErrorWithDetails(canonical.ErrProviderUnavailable, requestID, response.StatusCode >= 500, retryAfter, "provider request failed", details)
	}
}

func safeProviderToken(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 {
		return ""
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') &&
			(character < 'A' || character > 'Z') &&
			(character < '0' || character > '9') &&
			character != '_' && character != '-' && character != '.' && character != ':' {
			return ""
		}
	}
	return value
}

func passportErrorWithDetails(code canonical.ErrorCode, requestID string, retryable bool, retryAfterMS int, message string, details map[string]any) *canonical.PassportError {
	result := passportError(code, requestID, retryable, retryAfterMS, message)
	result.Details = details
	return result
}
