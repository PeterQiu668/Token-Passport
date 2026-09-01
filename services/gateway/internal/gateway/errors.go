package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func passportError(code canonical.ErrorCode, message, requestID string, retryable bool) *canonical.PassportError {
	return &canonical.PassportError{Code: code, Message: message, RequestID: requestID, Retryable: retryable}
}

func writeError(w http.ResponseWriter, err *canonical.PassportError) {
	if err == nil {
		err = passportError(canonical.ErrInternal, "internal gateway error", "unknown", false)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("x-request-id", err.RequestID)
	status := canonical.HTTPStatus(err.Code)
	switch string(err.Code) {
	case rateLimitedCode, concurrencyLimitedCode:
		status = http.StatusTooManyRequests
	case requestTooLargeCode:
		status = http.StatusRequestEntityTooLarge
	}
	if err.RetryAfterMS > 0 {
		w.Header().Set("Retry-After", strconv.Itoa((err.RetryAfterMS+999)/1000))
	}
	if err.Details != nil {
		if policy, ok := err.Details["policy_id"].(string); ok {
			w.Header().Set("X-RateLimit-Policy", policy)
		}
		if scope, ok := err.Details["scope"].(string); ok {
			w.Header().Set("X-RateLimit-Scope", scope)
		}
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorEnvelope{Error: err})
}

func decodeInternalError(resp *http.Response, requestID string) *canonical.PassportError {
	defer resp.Body.Close()
	var envelope errorEnvelope
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 64<<10))
	if err := decoder.Decode(&envelope); err == nil && envelope.Error != nil {
		if envelope.Error.RequestID == "" {
			envelope.Error.RequestID = requestID
		}
		return envelope.Error
	}
	code := canonical.ErrInternal
	retryable := resp.StatusCode >= 500
	if resp.StatusCode == http.StatusUnauthorized {
		code = canonical.ErrAuthenticationFailed
		retryable = false
	} else if resp.StatusCode == http.StatusForbidden {
		code = canonical.ErrAuthorizationDenied
		retryable = false
	} else if resp.StatusCode == http.StatusTooManyRequests {
		code = canonical.ErrFreeCapacityUnavailable
		retryable = true
	} else if resp.StatusCode >= 500 {
		code = canonical.ErrProviderUnavailable
	}
	return passportError(code, "internal service rejected the request", requestID, retryable)
}

func classifyClientError(err error, requestID string) *canonical.PassportError {
	if err == nil {
		return nil
	}
	var maxBytes *http.MaxBytesError
	if errors.As(err, &maxBytes) {
		return requestTooLargeError(requestID, maxBytes.Limit)
	}
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "unsupported") || strings.Contains(message, "unknown field") {
		return passportError(canonical.ErrUnsupportedFeature, err.Error(), requestID, false)
	}
	return passportError(canonical.ErrInvalidRequest, err.Error(), requestID, false)
}

func decisionError(requestID string, decision *limitDecision, concurrency bool) *canonical.PassportError {
	code := rateLimitedCode
	message := "request rate limit exceeded"
	if concurrency {
		code = concurrencyLimitedCode
		message = "request concurrency limit exceeded"
	}
	err := passportError(canonical.ErrorCode(code), message, requestID, true)
	err.RetryAfterMS = int(decision.RetryAfterMS)
	err.Details = map[string]any{
		"reason": decision.Reason, "policy_id": decision.Policy.ID,
		"scope": decision.Policy.Scope, "metric": decision.Policy.Metric,
		"limit": decision.Policy.Limit, "burst": decision.Policy.Burst,
		"window_seconds": decision.Policy.WindowSeconds, "current": decision.Current,
		"remaining": decision.Remaining, "evaluated_policy_ids": decision.Evaluated,
		"upstream_calls": 0,
	}
	return err
}
