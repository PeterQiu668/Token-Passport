package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
	w.WriteHeader(canonical.HTTPStatus(err.Code))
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
		return passportError(canonical.ErrInvalidRequest, "request body exceeds the configured limit", requestID, false)
	}
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "unsupported") || strings.Contains(message, "unknown field") {
		return passportError(canonical.ErrUnsupportedFeature, err.Error(), requestID, false)
	}
	return passportError(canonical.ErrInvalidRequest, err.Error(), requestID, false)
}
