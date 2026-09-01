package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func TestSSELeasesReleaseWhenClientCancels(t *testing.T) {
	dispatchStarted := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == authPath:
			writeTestJSON(w, http.StatusOK, Identity{TenantID: "tenant-a", UserID: "user-a"})
		case r.URL.Path == routePath:
			writeTestJSON(w, http.StatusOK, RouteDecision{
				RouteID: "route-a", ProviderID: "mock-free", ConnectionID: "connection-a",
				Model: "mock-model", ReservationID: "reservation-a", ReservationAmount: 32,
			})
		case strings.HasPrefix(r.URL.Path, "/internal/v1/reservations/"), r.URL.Path == receiptsPath:
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == dispatchPath:
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			writeCanonicalFrame(w, canonical.Event{RequestID: r.Header.Get("x-request-id"), Sequence: 0, Type: "response.created", CreatedAt: time.Now().UTC()})
			w.(http.Flusher).Flush()
			close(dispatchStarted)
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	cfg := Config{
		ControlURL: backend.URL, PolicyURL: backend.URL, TransportURL: backend.URL,
		InternalToken: "internal-test", RequestLimit: 1 << 20, RequestTimeout: 5 * time.Second,
	}
	server := NewServer(cfg, backend.Client(), nil)
	limiter := &fakeAdmissionLimiter{}
	server.limiter = limiter

	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"smart-auto","messages":[{"role":"user","content":"hello"}],"stream":true}`)).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer relay-test-key")
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.Handler().ServeHTTP(response, request)
	}()

	select {
	case <-dispatchStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("SSE dispatch did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Gateway did not propagate client cancellation")
	}
	if got := limiter.releases.Load(); got != 2 {
		t.Fatalf("released leases after cancellation = %d, want 2", got)
	}
	var envelope errorEnvelope
	_ = json.Unmarshal(response.Body.Bytes(), &envelope)
}
