package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

const gatewayFaultToken = "gateway-fault-token-123456789"

type faultState struct {
	mu            sync.Mutex
	blockedReason string
	selections    int
	dispatches    int
	locks         int
	receipts      int
	transitions   int
	lastScenario  string
	events        []string
}

func (s *faultState) add(event string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
}

func TestProviderFaultsAreVisibleAndNeverRetryIntoPaidCapacity(t *testing.T) {
	tests := []struct {
		scenario string
		wantCode canonical.ErrorCode
	}{
		{scenario: "401", wantCode: canonical.ErrProviderAuthFailed},
		{scenario: "429", wantCode: canonical.ErrProviderRateLimited},
		{scenario: "500", wantCode: canonical.ErrProviderUnavailable},
		{scenario: "timeout", wantCode: canonical.ErrDeadlineExceeded},
	}
	for _, test := range tests {
		t.Run(test.scenario, func(t *testing.T) {
			state := &faultState{}
			server, backend := newFaultGateway(t, state)
			defer backend.Close()

			response := invokeChat(t, server, test.scenario, false)
			if response.Code < 400 {
				t.Fatalf("fault returned status %d: %s", response.Code, response.Body.String())
			}
			assertErrorCode(t, response.Body.Bytes(), test.wantCode)
			if state.selections != 1 || state.dispatches != 1 {
				t.Fatalf("fault retried or switched route: selections=%d dispatches=%d", state.selections, state.dispatches)
			}
			if state.lastScenario != test.scenario {
				t.Fatalf("transport scenario = %q, want %q", state.lastScenario, test.scenario)
			}
			if state.receipts != 1 || state.transitions < 2 {
				t.Fatalf("failure was not finalized: receipts=%d transitions=%d", state.receipts, state.transitions)
			}
		})
	}
}

func TestQuotaExhaustionAndPromotionExpiryFailBeforeUpstream(t *testing.T) {
	for _, reason := range []string{"quota_exhausted", "promotion_expired"} {
		t.Run(reason, func(t *testing.T) {
			state := &faultState{blockedReason: reason}
			server, backend := newFaultGateway(t, state)
			defer backend.Close()
			response := invokeChat(t, server, "", false)
			if response.Code != http.StatusTooManyRequests {
				t.Fatalf("blocked status = %d, body = %s", response.Code, response.Body.String())
			}
			assertErrorCode(t, response.Body.Bytes(), canonical.ErrFreeCapacityUnavailable)
			if !strings.Contains(response.Body.String(), reason) {
				t.Fatalf("blocked reason %q was silently lost: %s", reason, response.Body.String())
			}
			if state.dispatches != 0 || state.transitions != 0 {
				t.Fatalf("blocked request reached upstream: dispatches=%d transitions=%d", state.dispatches, state.transitions)
			}
		})
	}
}

func TestVisibleStreamInterruptionLocksRouteAndDoesNotSwitch(t *testing.T) {
	state := &faultState{}
	server, backend := newFaultGateway(t, state)
	defer backend.Close()
	response := invokeChat(t, server, "mid-stream-failure", true)
	body := response.Body.String()
	if response.Code != http.StatusOK || !strings.Contains(body, "visible mock") {
		t.Fatalf("visible stream delta missing: status=%d body=%s", response.Code, body)
	}
	if !strings.Contains(body, string(canonical.ErrStreamInterrupted)) {
		t.Fatalf("stream interruption was silently lost: %s", body)
	}
	if state.selections != 1 || state.dispatches != 1 || state.locks != 1 {
		t.Fatalf("stream switched or did not lock: selections=%d dispatches=%d locks=%d", state.selections, state.dispatches, state.locks)
	}
	if state.receipts != 1 || state.transitions < 2 {
		t.Fatalf("stream failure was not finalized: receipts=%d transitions=%d", state.receipts, state.transitions)
	}
}

func TestFaultInjectionRequiresDevelopmentTokenBeforeRouteSelection(t *testing.T) {
	state := &faultState{}
	server, backend := newFaultGateway(t, state)
	defer backend.Close()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"smart-auto","messages":[{"role":"user","content":"hello"}]}`))
	request.Header.Set("Authorization", "Bearer relay-test-key")
	request.Header.Set("X-Passport-Test-Scenario", "500")
	request.Header.Set("X-Passport-Test-Token", "wrong-token")
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("unauthorized fault injection status = %d", response.Code)
	}
	if state.selections != 0 || state.dispatches != 0 {
		t.Fatal("unauthorized fault injection caused route side effects")
	}
}

func newFaultGateway(t *testing.T, state *faultState) (*Server, *httptest.Server) {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == authPath:
			writeTestJSON(w, http.StatusOK, Identity{TenantID: "tenant-a", UserID: "user-a"})
		case r.URL.Path == routePath:
			state.selections++
			if state.blockedReason != "" {
				writeTestJSON(w, http.StatusTooManyRequests, errorEnvelope{Error: &canonical.PassportError{
					Code: canonical.ErrFreeCapacityUnavailable, Message: state.blockedReason,
					RequestID: "req_blocked", Retryable: false, Details: map[string]any{"reason": state.blockedReason},
				}})
				return
			}
			writeTestJSON(w, http.StatusOK, RouteDecision{
				RouteID: "route-free-only", ProviderID: "mock-free", ConnectionID: "connection-owner-a",
				Model: "mock-model", TargetURL: "http://mock.invalid/v1/chat/completions",
				CredentialGrant: "one-time-grant", ReservationID: "reservation-free", ReservationAmount: 2048,
				Reason: "owner_scoped_free_candidate",
			})
		case r.URL.Path == lockRoutePath:
			state.locks++
			state.add("route_locked")
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(r.URL.Path, "/internal/v1/reservations/"):
			state.transitions++
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == receiptsPath:
			state.receipts++
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == dispatchPath:
			state.dispatches++
			state.lastScenario = r.Header.Get("X-Passport-Test-Scenario")
			handleFaultTransport(w, r, state.lastScenario)
		default:
			http.NotFound(w, r)
		}
	}))
	cfg := Config{
		ControlURL: backend.URL, PolicyURL: backend.URL, TransportURL: backend.URL,
		InternalToken: "internal-test-token", RequestLimit: 1 << 20, RequestTimeout: 120 * time.Millisecond,
		Environment: "development", DevFaultsEnabled: true, DevFaultToken: gatewayFaultToken,
	}
	return NewServer(cfg, backend.Client(), nil), backend
}

func handleFaultTransport(w http.ResponseWriter, r *http.Request, scenario string) {
	requestID := r.Header.Get("x-request-id")
	switch scenario {
	case "401":
		writeTestJSON(w, http.StatusBadGateway, errorEnvelope{Error: &canonical.PassportError{Code: canonical.ErrProviderAuthFailed, Message: "provider credential rejected", RequestID: requestID}})
	case "429":
		writeTestJSON(w, http.StatusTooManyRequests, errorEnvelope{Error: &canonical.PassportError{Code: canonical.ErrProviderRateLimited, Message: "provider rate limited", RequestID: requestID, Retryable: true, RetryAfterMS: 1000}})
	case "500":
		writeTestJSON(w, http.StatusServiceUnavailable, errorEnvelope{Error: &canonical.PassportError{Code: canonical.ErrProviderUnavailable, Message: "provider unavailable", RequestID: requestID, Retryable: true}})
	case "timeout":
		select {
		case <-r.Context().Done():
		case <-time.After(500 * time.Millisecond):
		}
	case "mid-stream-failure":
		flusher := w.(http.Flusher)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		writeCanonicalFrame(w, canonical.Event{RequestID: requestID, Sequence: 0, Type: "response.created", CreatedAt: time.Now().UTC()})
		writeCanonicalFrame(w, canonical.Event{RequestID: requestID, Sequence: 1, Type: "content.delta", CreatedAt: time.Now().UTC(), Visible: true, TextDelta: "visible mock"})
		flusher.Flush()
	default:
		events := []canonical.Event{
			{RequestID: requestID, Sequence: 0, Type: "response.created", CreatedAt: time.Now().UTC()},
			{RequestID: requestID, Sequence: 1, Type: "content.delta", CreatedAt: time.Now().UTC(), Visible: true, TextDelta: "mock success"},
			{RequestID: requestID, Sequence: 2, Type: "response.completed", CreatedAt: time.Now().UTC(), Usage: &canonical.Usage{InputTokens: 1, OutputTokens: 1, Confidence: "provider_reported"}},
		}
		writeTestJSON(w, http.StatusOK, dispatchResponse{Events: events})
	}
}

func invokeChat(t *testing.T, server *Server, scenario string, stream bool) *httptest.ResponseRecorder {
	t.Helper()
	body := fmt.Sprintf(`{"model":"smart-auto","messages":[{"role":"user","content":"hello"}],"stream":%t}`, stream)
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer relay-test-key")
	if scenario != "" {
		request.Header.Set("X-Passport-Test-Scenario", scenario)
		request.Header.Set("X-Passport-Test-Token", gatewayFaultToken)
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	return response
}

func writeCanonicalFrame(w io.Writer, event canonical.Event) {
	payload, _ := json.Marshal(event)
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event.Type, payload)
}

func writeTestJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func assertErrorCode(t *testing.T, body []byte, code canonical.ErrorCode) {
	t.Helper()
	var envelope errorEnvelope
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&envelope); err != nil || envelope.Error == nil {
		t.Fatalf("invalid error envelope: %s", body)
	}
	if envelope.Error.Code != code {
		t.Fatalf("error code = %s, want %s: %s", envelope.Error.Code, code, body)
	}
}
