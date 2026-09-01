package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func TestStage2SixLayerAtomicRateLimitsIntegration(t *testing.T) {
	address := stage2RedisAddress(t)
	for _, scope := range []string{"tenant", "user", "relay_key", "ip", "alias", "connection"} {
		t.Run(scope, func(t *testing.T) {
			policy := RateLimitPolicy{
				ID: "stage2-" + scope, TenantID: "*", Scope: scope, Metric: "requests",
				Limit: 1, WindowSeconds: 60, Enabled: true, Version: 1,
			}
			limiter := stage2Limiter(t, address, []RateLimitPolicy{policy}, 0)
			subject := stage2Subject()
			var allowed atomic.Int64
			var failures atomic.Int64
			var group sync.WaitGroup
			for range 32 {
				group.Add(1)
				go func() {
					defer group.Done()
					decision, err := limiter.Check(context.Background(), subject, map[string]bool{scope: true})
					if err != nil {
						failures.Add(1)
						return
					}
					if decision.Allowed {
						allowed.Add(1)
					}
				}()
			}
			group.Wait()
			if failures.Load() != 0 {
				t.Fatalf("Redis checks failed = %d", failures.Load())
			}
			if allowed.Load() != 1 {
				t.Fatalf("%s atomic admissions = %d, want 1", scope, allowed.Load())
			}
			decision, err := limiter.Check(context.Background(), subject, map[string]bool{scope: true})
			if err != nil || decision.Allowed || decision.Policy.Scope != scope || decision.RetryAfterMS <= 0 {
				t.Fatalf("%s denial is not explainable: decision=%#v err=%v", scope, decision, err)
			}
			keys := stage2Keys(t, limiter, "tp:"+safeSegment(limiter.environment)+":limit:v1:*")
			if len(keys) != 1 {
				t.Fatalf("%s Redis key count = %d, want 1: %v", scope, len(keys), keys)
			}
			for _, key := range keys {
				if strings.Contains(key, subject.RelayKey) || strings.Contains(key, subject.IP) {
					t.Fatal("raw Relay Key or IP leaked into Redis key")
				}
			}
		})
	}
}

func TestStage2StrictestRuleAnd429Integration(t *testing.T) {
	address := stage2RedisAddress(t)
	policies := []RateLimitPolicy{
		{ID: "wide-user-rpm", TenantID: "*", Scope: "user", Metric: "requests", Limit: 20, WindowSeconds: 60, Enabled: true, Version: 1},
		{ID: "strict-user-rpm", TenantID: "*", Scope: "user", Metric: "requests", Limit: 1, WindowSeconds: 60, Enabled: true, Version: 2},
	}
	limiter := stage2Limiter(t, address, policies, 0)
	subject := stage2Subject()
	first, err := limiter.Check(context.Background(), subject, map[string]bool{"user": true})
	if err != nil || !first.Allowed {
		t.Fatalf("first request rejected: decision=%#v err=%v", first, err)
	}
	denied, err := limiter.Check(context.Background(), subject, map[string]bool{"user": true})
	if err != nil || denied.Allowed {
		t.Fatalf("second request was not denied: decision=%#v err=%v", denied, err)
	}
	if denied.Policy.ID != "strict-user-rpm" || denied.RetryAfterMS < 1 || denied.RetryAfterMS > 60000 {
		t.Fatalf("wrong effective policy or retry: %#v", denied)
	}
	response := httptest.NewRecorder()
	writeError(response, decisionError("req_stage2", denied, false))
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("HTTP status = %d, want 429", response.Code)
	}
	retrySeconds, parseErr := strconv.Atoi(response.Header().Get("Retry-After"))
	if parseErr != nil || retrySeconds < 1 || retrySeconds > 60 {
		t.Fatalf("Retry-After = %q", response.Header().Get("Retry-After"))
	}
	if response.Header().Get("X-RateLimit-Policy") != "strict-user-rpm" || response.Header().Get("X-RateLimit-Scope") != "user" {
		t.Fatalf("explanation headers missing: %#v", response.Header())
	}
	var envelope errorEnvelope
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || envelope.Error == nil || envelope.Error.Code != canonical.ErrorCode(rateLimitedCode) {
		t.Fatalf("invalid explainable error: %s", response.Body.String())
	}
}

func TestStage2SixLayerConcurrencyLeaseReleaseIntegration(t *testing.T) {
	address := stage2RedisAddress(t)
	policies := make([]RateLimitPolicy, 0, 6)
	for _, scope := range []string{"tenant", "user", "relay_key", "ip", "alias", "connection"} {
		policies = append(policies, RateLimitPolicy{
			ID: "stage2-" + scope + "-concurrent", TenantID: "*", Scope: scope,
			Metric: "concurrent", Limit: 1, WindowSeconds: 60, Enabled: true, Version: 1,
		})
	}
	limiter := stage2Limiter(t, address, policies, 0)
	subject := stage2Subject()
	scopes := map[string]bool{"tenant": true, "user": true, "relay_key": true, "ip": true, "alias": true, "connection": true}
	lease, decision, err := limiter.Acquire(context.Background(), subject, scopes, false)
	if err != nil || !decision.Allowed {
		t.Fatalf("first lease rejected: decision=%#v err=%v", decision, err)
	}
	_, denied, err := limiter.Acquire(context.Background(), subject, scopes, false)
	if err != nil || denied.Allowed || denied.RetryAfterMS <= 0 {
		t.Fatalf("second lease was not atomically denied: decision=%#v err=%v", denied, err)
	}
	if err := lease.Release(context.Background()); err != nil {
		t.Fatalf("lease release failed: %v", err)
	}
	recovered, decision, err := limiter.Acquire(context.Background(), subject, scopes, false)
	if err != nil || !decision.Allowed {
		t.Fatalf("capacity did not recover: decision=%#v err=%v", decision, err)
	}
	if err := recovered.Release(context.Background()); err != nil {
		t.Fatalf("recovered lease release failed: %v", err)
	}
	if active := stage2ActiveLeases(t, limiter); active != 0 {
		t.Fatalf("active leases after release = %d, want 0", active)
	}
}

func TestStage2SSEClientCancelReleasesRedisLeasesIntegration(t *testing.T) {
	address := stage2RedisAddress(t)
	dispatchStarted := make(chan struct{})
	var dispatchOnce sync.Once
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == authPath:
			writeTestJSON(w, http.StatusOK, Identity{TenantID: "tenant-stage2", UserID: "user-stage2"})
		case r.URL.Path == routePath:
			writeTestJSON(w, http.StatusOK, RouteDecision{
				RouteID: "route-stage2", ProviderID: "mock-free", ConnectionID: "connection-stage2",
				Model: "mock-model", ReservationID: "reservation-stage2", ReservationAmount: 32,
			})
		case strings.HasPrefix(r.URL.Path, "/internal/v1/reservations/"), r.URL.Path == receiptsPath:
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == dispatchPath:
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			writeCanonicalFrame(w, canonical.Event{RequestID: r.Header.Get("x-request-id"), Sequence: 0, Type: "response.created", CreatedAt: time.Now().UTC()})
			w.(http.Flusher).Flush()
			dispatchOnce.Do(func() { close(dispatchStarted) })
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	cfg := Config{
		ControlURL: backend.URL, PolicyURL: backend.URL, TransportURL: backend.URL,
		InternalToken: "stage2-internal", RequestLimit: 1 << 20, RequestTimeout: 5 * time.Second,
		Environment:      "stage2-" + strings.TrimPrefix(newRequestID(), "req_"),
		RateLimitEnabled: true, RedisAddress: address,
		RateLimitDigestKey:    []byte("stage2-integration-digest-key-0001"),
		RedisOperationTimeout: time.Second, ConcurrencyLeaseDuration: 3 * time.Second, GlobalConcurrencyLimit: 2,
		RateLimitPolicies: []RateLimitPolicy{
			{ID: "tenant-sse", TenantID: "*", Scope: "tenant", Metric: "sse_concurrent", Limit: 1, WindowSeconds: 60, Enabled: true},
			{ID: "connection-sse", TenantID: "*", Scope: "connection", Metric: "sse_concurrent", Limit: 1, WindowSeconds: 60, Enabled: true},
		},
	}
	server := NewServer(cfg, backend.Client(), nil)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"smart-auto","messages":[{"role":"user","content":"stage2"}],"stream":true}`)).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer stage2-redacted-relay")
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
		t.Fatal("Gateway did not propagate SSE cancellation")
	}
	limiter := server.limiter.(*redisLimiter)
	if active := stage2ActiveLeases(t, limiter); active != 0 {
		t.Fatalf("active SSE leases after cancellation = %d, want 0", active)
	}
}

func TestStage2RequestBody413Integration(t *testing.T) {
	cfg := Config{RequestLimit: 64, RequestTimeout: time.Second, InternalToken: "stage2", ControlURL: "http://invalid", PolicyURL: "http://invalid", TransportURL: "http://invalid"}
	server := NewServer(cfg, nil, nil)
	defer server.Close()
	request := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(strings.Repeat("x", 65)))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413: %s", response.Code, response.Body.String())
	}
	assertErrorCode(t, response.Body.Bytes(), canonical.ErrorCode(requestTooLargeCode))
}

func TestStage2RedisFailureFailsClosedIntegration(t *testing.T) {
	state := &faultState{}
	server, backend := newFaultGateway(t, state)
	defer backend.Close()
	server.cfg.RequestTimeout = time.Second
	failing := newRedisLimiter(Config{
		Environment: "stage2-failure", RedisAddress: "127.0.0.1:1",
		RateLimitDigestKey:    []byte("stage2-integration-digest-key-0001"),
		RedisOperationTimeout: 50 * time.Millisecond, ConcurrencyLeaseDuration: 3 * time.Second,
		RateLimitPolicies: []RateLimitPolicy{
			{ID: "tenant-rpm", TenantID: "*", Scope: "tenant", Metric: "requests", Limit: 1, WindowSeconds: 60, Enabled: true},
		},
	})
	defer failing.Close()
	server.limiter = failing
	response := invokeChat(t, server, "", false)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", response.Code, response.Body.String())
	}
	assertErrorCode(t, response.Body.Bytes(), canonical.ErrProviderUnavailable)
	if state.selections != 0 || state.dispatches != 0 {
		t.Fatalf("Redis failure escaped fail-closed boundary: selections=%d dispatches=%d", state.selections, state.dispatches)
	}
}

func stage2RedisAddress(t *testing.T) string {
	t.Helper()
	address := strings.TrimSpace(os.Getenv("GATEWAY_TEST_REDIS_ADDR"))
	if address == "" {
		t.Skip("set GATEWAY_TEST_REDIS_ADDR to run Stage 2 Redis integration")
	}
	return address
}

func stage2Limiter(t *testing.T, address string, policies []RateLimitPolicy, global int64) *redisLimiter {
	t.Helper()
	environment := "stage2-" + strings.TrimPrefix(newRequestID(), "req_")
	limiter := newRedisLimiter(Config{
		Environment: environment, RedisAddress: address,
		RateLimitDigestKey: []byte("stage2-integration-digest-key-0001"),
		RateLimitPolicies:  policies, RedisOperationTimeout: time.Second,
		ConcurrencyLeaseDuration: 3 * time.Second, GlobalConcurrencyLimit: global,
	})
	if err := limiter.Health(context.Background()); err != nil {
		_ = limiter.Close()
		t.Fatalf("Redis unavailable: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		keys := stage2Keys(t, limiter, "tp:"+safeSegment(environment)+":*")
		if len(keys) > 0 {
			_ = limiter.client.Del(ctx, keys...).Err()
		}
		_ = limiter.Close()
	})
	return limiter
}

func stage2Subject() limitSubject {
	return limitSubject{
		TenantID: "tenant-stage2", UserID: "user-stage2",
		RelayKey: "stage2-redacted-relay", IP: "198.51.100.27",
		Alias: "smart-auto", Connection: "connection-stage2", RequestBytes: 128, Stream: true,
	}
}

func stage2Keys(t *testing.T, limiter *redisLimiter, pattern string) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var keys []string
	iterator := limiter.client.Scan(ctx, 0, pattern, 100).Iterator()
	for iterator.Next(ctx) {
		keys = append(keys, iterator.Val())
	}
	if err := iterator.Err(); err != nil {
		t.Fatalf("scan Redis keys: %v", err)
	}
	return keys
}

func stage2ActiveLeases(t *testing.T, limiter *redisLimiter) int64 {
	t.Helper()
	var total int64
	for _, key := range stage2Keys(t, limiter, "tp:"+safeSegment(limiter.environment)+":concurrency:v2:*") {
		count, err := limiter.client.ZCard(context.Background(), key).Result()
		if err != nil {
			t.Fatalf("read lease count for %s: %v", key, err)
		}
		total += count
	}
	return total
}

func stage2TestName(scope string) string {
	return fmt.Sprintf("stage2-%s", scope)
}
