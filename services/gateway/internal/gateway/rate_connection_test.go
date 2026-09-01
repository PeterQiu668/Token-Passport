package gateway

import (
	"context"
	"net/http"
	"testing"
	"time"
)

func TestConnectionLimitRunsAfterRouteAndBeforeDispatch(t *testing.T) {
	state := &faultState{}
	server, backend := newFaultGateway(t, state)
	defer backend.Close()
	limiter := &connectionDenyLimiter{}
	server.limiter = limiter
	response := invokeChat(t, server, "", false)
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429: %s", response.Code, response.Body.String())
	}
	if state.selections != 1 || state.dispatches != 0 {
		t.Fatalf("connection limit location wrong: selections=%d dispatches=%d", state.selections, state.dispatches)
	}
	if state.transitions == 0 || state.receipts == 0 {
		t.Fatalf("route reservation was not released: transitions=%d receipts=%d", state.transitions, state.receipts)
	}
}

type connectionDenyLimiter struct{}

func (connectionDenyLimiter) Health(context.Context) error { return nil }
func (connectionDenyLimiter) Close() error                 { return nil }
func (connectionDenyLimiter) Check(_ context.Context, subject limitSubject, _ map[string]bool) (*limitDecision, error) {
	if subject.Connection == "" {
		return &limitDecision{Allowed: true}, nil
	}
	return &limitDecision{
		Allowed: false,
		Policy: RateLimitPolicy{
			ID: "connection-rpm", Scope: "connection", Metric: "requests",
			Limit: 1, WindowSeconds: 60,
		},
		RetryAfterMS: int64(time.Second / time.Millisecond), Reason: "rate_limit_exceeded",
		Evaluated: []string{"connection-rpm"},
	}, nil
}
func (connectionDenyLimiter) Acquire(ctx context.Context, _ limitSubject, _ map[string]bool, _ bool) (admissionLease, *limitDecision, error) {
	return noopLease{ctx: ctx}, &limitDecision{Allowed: true}, nil
}
