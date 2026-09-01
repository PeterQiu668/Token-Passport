package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func TestMatchingPoliciesUsesStrictestRuleAndHidesSensitiveDimensions(t *testing.T) {
	narrow := "user-a"
	limiter := &redisLimiter{
		environment: "test", digestKey: []byte("01234567890123456789012345678901"),
		policies: []RateLimitPolicy{
			{ID: "wide", TenantID: "*", Scope: "user", ScopeID: &narrow, Metric: "requests", Limit: 100, WindowSeconds: 60, Enabled: true},
			{ID: "strict", TenantID: "*", Scope: "user", ScopeID: &narrow, Metric: "requests", Limit: 10, WindowSeconds: 60, Enabled: true},
			{ID: "relay", TenantID: "*", Scope: "relay_key", Metric: "requests", Limit: 10, WindowSeconds: 60, Enabled: true},
			{ID: "ip", TenantID: "*", Scope: "ip", Metric: "requests", Limit: 10, WindowSeconds: 60, Enabled: true},
		},
	}
	subject := limitSubject{TenantID: "tenant-a", UserID: narrow, RelayKey: "relay-super-secret", IP: "203.0.113.9"}
	policies := limiter.matching(subject, map[string]bool{"user": true, "relay_key": true, "ip": true}, map[string]bool{"requests": true})
	if len(policies) != 3 {
		t.Fatalf("effective policies = %d, want 3", len(policies))
	}
	keys := ""
	foundStrict := false
	for _, policy := range policies {
		keys += policy.Key
		if policy.Policy.ID == "strict" {
			foundStrict = true
		}
		if policy.Policy.ID == "wide" {
			t.Fatal("less restrictive policy sharing the same Redis key was retained")
		}
	}
	if !foundStrict {
		t.Fatal("strictest policy was not retained")
	}
	if strings.Contains(keys, subject.RelayKey) || strings.Contains(keys, subject.IP) {
		t.Fatal("raw Relay Key or IP leaked into Redis keys")
	}
	if !strings.Contains(keys, "tp:test:limit:v1:tenant-a:") {
		t.Fatalf("environment or tenant ownership missing from keys: %s", keys)
	}
}

func TestRequestBodyLimitReturns413BeforeAuthentication(t *testing.T) {
	cfg := Config{RequestLimit: 64, RequestTimeout: time.Second, InternalToken: "test", ControlURL: "http://invalid", PolicyURL: "http://invalid", TransportURL: "http://invalid"}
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

func TestRateLimitResponseIsExplainableAndHasRetryAfter(t *testing.T) {
	state := &faultState{}
	server, backend := newFaultGateway(t, state)
	defer backend.Close()
	server.cfg.RequestTimeout = time.Second
	server.limiter = &fakeAdmissionLimiter{checkDecision: &limitDecision{
		Allowed: false, Policy: RateLimitPolicy{ID: "tenant-rpm", Scope: "tenant", Metric: "requests", Limit: 1, WindowSeconds: 60},
		RetryAfterMS: 1250, Reason: "rate_limit_exceeded", Evaluated: []string{"tenant-rpm", "user-rpm"},
	}}
	response := invokeChat(t, server, "", false)
	if response.Code != http.StatusTooManyRequests || response.Header().Get("Retry-After") != "2" {
		t.Fatalf("status=%d retry-after=%q body=%s", response.Code, response.Header().Get("Retry-After"), response.Body.String())
	}
	if response.Header().Get("X-RateLimit-Policy") != "tenant-rpm" || response.Header().Get("X-RateLimit-Scope") != "tenant" {
		t.Fatalf("rate limit explanation headers missing: %#v", response.Header())
	}
	assertErrorCode(t, response.Body.Bytes(), canonical.ErrorCode(rateLimitedCode))
	if state.selections != 0 || state.dispatches != 0 {
		t.Fatal("rate-limited request reached route selection or dispatch")
	}
}

func TestSSELeasesReleaseAtStreamEnd(t *testing.T) {
	state := &faultState{}
	server, backend := newFaultGateway(t, state)
	defer backend.Close()
	limiter := &fakeAdmissionLimiter{}
	server.limiter = limiter
	response := invokeChat(t, server, "", true)
	if response.Code != http.StatusOK {
		t.Fatalf("stream status = %d: %s", response.Code, response.Body.String())
	}
	if got := limiter.releases.Load(); got != 2 {
		t.Fatalf("released leases = %d, want pre-route and connection leases", got)
	}
}

func TestRedisLuaRateAndConcurrencyAreAtomic(t *testing.T) {
	address := strings.TrimSpace(os.Getenv("GATEWAY_TEST_REDIS_ADDR"))
	if address == "" {
		t.Skip("set GATEWAY_TEST_REDIS_ADDR to run Redis Lua integration")
	}
	environment := "test-" + strings.TrimPrefix(newRequestID(), "req_")
	cfg := Config{
		Environment: environment, RedisAddress: address, RateLimitDigestKey: []byte("01234567890123456789012345678901"),
		RedisOperationTimeout: time.Second, ConcurrencyLeaseDuration: 3 * time.Second, GlobalConcurrencyLimit: 0,
		RateLimitPolicies: []RateLimitPolicy{
			{ID: "tenant-three", TenantID: "*", Scope: "tenant", Metric: "requests", Limit: 3, WindowSeconds: 60, Enabled: true},
			{ID: "tenant-two-concurrent", TenantID: "*", Scope: "tenant", Metric: "concurrent", Limit: 2, WindowSeconds: 60, Enabled: true},
		},
	}
	limiter := newRedisLimiter(cfg)
	defer limiter.Close()
	if err := limiter.Health(context.Background()); err != nil {
		t.Fatalf("Redis unavailable: %v", err)
	}
	subject := limitSubject{TenantID: "tenant-a", UserID: "user-a", RelayKey: "relay", IP: "127.0.0.1", Alias: "smart-auto"}
	var allowed atomic.Int64
	var group sync.WaitGroup
	for range 40 {
		group.Add(1)
		go func() {
			defer group.Done()
			decision, err := limiter.Check(context.Background(), subject, map[string]bool{"tenant": true})
			if err != nil {
				t.Errorf("rate check: %v", err)
				return
			}
			if decision.Allowed {
				allowed.Add(1)
			}
		}()
	}
	group.Wait()
	if allowed.Load() != 3 {
		t.Fatalf("atomic rate admissions = %d, want 3", allowed.Load())
	}

	leases := make(chan admissionLease, 10)
	allowed.Store(0)
	for range 20 {
		group.Add(1)
		go func() {
			defer group.Done()
			lease, decision, err := limiter.Acquire(context.Background(), subject, map[string]bool{"tenant": true}, false)
			if err != nil {
				t.Errorf("concurrency acquire: %v", err)
				return
			}
			if decision.Allowed {
				allowed.Add(1)
				leases <- lease
			}
		}()
	}
	group.Wait()
	close(leases)
	if allowed.Load() != 2 {
		t.Fatalf("atomic concurrency admissions = %d, want 2", allowed.Load())
	}
	for lease := range leases {
		if err := lease.Release(context.Background()); err != nil {
			t.Errorf("release lease: %v", err)
		}
	}
	lease, decision, err := limiter.Acquire(context.Background(), subject, map[string]bool{"tenant": true}, false)
	if err != nil || !decision.Allowed {
		t.Fatalf("capacity did not recover after release: decision=%#v err=%v", decision, err)
	}
	_ = lease.Release(context.Background())
}

type fakeAdmissionLimiter struct {
	checkDecision   *limitDecision
	acquireDecision *limitDecision
	releases        atomic.Int64
}

func (l *fakeAdmissionLimiter) Health(context.Context) error { return nil }
func (l *fakeAdmissionLimiter) Close() error                 { return nil }

func (l *fakeAdmissionLimiter) Check(context.Context, limitSubject, map[string]bool) (*limitDecision, error) {
	if l.checkDecision != nil {
		return l.checkDecision, nil
	}
	return &limitDecision{Allowed: true}, nil
}

func (l *fakeAdmissionLimiter) Acquire(ctx context.Context, _ limitSubject, _ map[string]bool, _ bool) (admissionLease, *limitDecision, error) {
	decision := l.acquireDecision
	if decision == nil {
		decision = &limitDecision{Allowed: true}
	}
	if !decision.Allowed {
		return nil, decision, nil
	}
	return &fakeAdmissionLease{ctx: ctx, releases: &l.releases}, decision, nil
}

type fakeAdmissionLease struct {
	ctx      context.Context
	releases *atomic.Int64
	once     sync.Once
}

func (l *fakeAdmissionLease) Context() context.Context { return l.ctx }
func (l *fakeAdmissionLease) Release(context.Context) error {
	l.once.Do(func() { l.releases.Add(1) })
	return nil
}

func decodeError(t *testing.T, response *httptest.ResponseRecorder) *canonical.PassportError {
	t.Helper()
	var envelope errorEnvelope
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil || envelope.Error == nil {
		t.Fatalf("invalid error response: %s", response.Body.String())
	}
	return envelope.Error
}
