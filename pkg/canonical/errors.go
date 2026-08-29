package canonical

import "net/http"

type ErrorCode string

const (
	ErrAuthenticationFailed    ErrorCode = "AUTHENTICATION_FAILED"
	ErrAuthorizationDenied     ErrorCode = "AUTHORIZATION_DENIED"
	ErrInvalidRequest          ErrorCode = "INVALID_REQUEST"
	ErrUnsupportedFeature      ErrorCode = "UNSUPPORTED_FEATURE"
	ErrModelAliasNotFound      ErrorCode = "MODEL_ALIAS_NOT_FOUND"
	ErrFreeCapacityUnavailable ErrorCode = "FREE_CAPACITY_UNAVAILABLE"
	ErrQuotaReservationFailed  ErrorCode = "QUOTA_RESERVATION_FAILED"
	ErrProviderAuthFailed      ErrorCode = "PROVIDER_AUTH_FAILED"
	ErrProviderRateLimited     ErrorCode = "PROVIDER_RATE_LIMITED"
	ErrProviderUnavailable     ErrorCode = "PROVIDER_UNAVAILABLE"
	ErrDeadlineExceeded        ErrorCode = "DEADLINE_EXCEEDED"
	ErrStreamInterrupted       ErrorCode = "STREAM_INTERRUPTED"
	ErrInternal                ErrorCode = "INTERNAL_ERROR"
)

type PassportError struct {
	Code         ErrorCode      `json:"code"`
	Message      string         `json:"message"`
	RequestID    string         `json:"request_id"`
	Retryable    bool           `json:"retryable"`
	RetryAfterMS int            `json:"retry_after_ms,omitempty"`
	Details      map[string]any `json:"details,omitempty"`
}

func (e *PassportError) Error() string { return string(e.Code) + ": " + e.Message }

func HTTPStatus(code ErrorCode) int {
	switch code {
	case ErrAuthenticationFailed:
		return http.StatusUnauthorized
	case ErrAuthorizationDenied:
		return http.StatusForbidden
	case ErrInvalidRequest, ErrUnsupportedFeature, ErrModelAliasNotFound:
		return http.StatusBadRequest
	case ErrFreeCapacityUnavailable, ErrQuotaReservationFailed:
		return http.StatusTooManyRequests
	case ErrProviderRateLimited:
		return http.StatusTooManyRequests
	case ErrProviderUnavailable, ErrDeadlineExceeded:
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}
