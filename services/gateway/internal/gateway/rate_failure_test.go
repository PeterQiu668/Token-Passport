package gateway

import (
	"context"
	"net/http"
	"testing"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func TestAdmissionBackendFailureFailsClosedBeforeRoute(t *testing.T) {
	state := &faultState{}
	server, backend := newFaultGateway(t, state)
	defer backend.Close()
	server.limiter = failingAdmissionLimiter{}
	response := invokeChat(t, server, "", false)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", response.Code, response.Body.String())
	}
	assertErrorCode(t, response.Body.Bytes(), canonical.ErrProviderUnavailable)
	if state.selections != 0 || state.dispatches != 0 {
		t.Fatal("admission backend failure reached route selection or dispatch")
	}
}

type failingAdmissionLimiter struct{}

func (failingAdmissionLimiter) Health(context.Context) error { return context.DeadlineExceeded }
func (failingAdmissionLimiter) Close() error                 { return nil }
func (failingAdmissionLimiter) Check(context.Context, limitSubject, map[string]bool) (*limitDecision, error) {
	return nil, context.DeadlineExceeded
}
func (failingAdmissionLimiter) Acquire(context.Context, limitSubject, map[string]bool, bool) (admissionLease, *limitDecision, error) {
	return nil, nil, context.DeadlineExceeded
}
