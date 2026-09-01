package policy

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

func newReliabilityHarness() (*ReliabilityEngine, *time.Time) {
	now := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	engine := NewReliabilityEngine(ReliabilityConfig{
		FailureThreshold: 2,
		OpenDuration:     10 * time.Second,
		BaseBackoff:      100 * time.Millisecond,
		MaxBackoff:       2 * time.Second,
		MaxRetryAfter:    2 * time.Second,
		FailurePenalty:   30,
		RatePenalty:      15,
		SuccessRecovery:  20,
		Now:              func() time.Time { return now },
		Jitter:           func(max time.Duration) time.Duration { return max / 2 },
	})
	return engine, &now
}

func completeOutcome(t *testing.T, engine *ReliabilityEngine, outcome AttemptOutcome) {
	t.Helper()
	permit, err := engine.BeginAttempt(requirement(), eligibleCandidate())
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.CompleteAttempt(permit, outcome); err != nil {
		t.Fatal(err)
	}
}

func TestReliabilityCircuitHalfOpenAndRecovery(t *testing.T) {
	engine, now := newReliabilityHarness()
	completeOutcome(t, engine, AttemptOutcome{StatusCode: http.StatusBadGateway})
	completeOutcome(t, engine, AttemptOutcome{TimedOut: true})
	projected, snapshot, err := engine.ProjectCandidate(requirement(), eligibleCandidate())
	if err != nil || snapshot.Breaker.State != CircuitOpen || projected.HealthPercent != 40 {
		t.Fatalf("unexpected open snapshot: candidate=%#v snapshot=%#v err=%v", projected, snapshot, err)
	}
	if _, err := engine.BeginAttempt(requirement(), eligibleCandidate()); !errors.Is(err, ErrCircuitUnavailable) {
		t.Fatalf("open circuit permit error=%v", err)
	}
	*now = now.Add(11 * time.Second)
	permit, err := engine.BeginAttempt(requirement(), eligibleCandidate())
	if err != nil || !permit.halfOpen {
		t.Fatalf("half-open probe unavailable: permit=%#v err=%v", permit, err)
	}
	if _, err := engine.BeginAttempt(requirement(), eligibleCandidate()); !errors.Is(err, ErrCircuitUnavailable) {
		t.Fatalf("second half-open probe error=%v", err)
	}
	if err := engine.CompleteAttempt(permit, AttemptOutcome{StatusCode: http.StatusOK}); err != nil {
		t.Fatal(err)
	}
	_, snapshot, err = engine.ProjectCandidate(requirement(), eligibleCandidate())
	if err != nil || snapshot.Breaker.State != CircuitClosed || snapshot.HealthPercent != 60 {
		t.Fatalf("recovery snapshot=%#v err=%v", snapshot, err)
	}
}

func TestReliabilityAuthFailureNeedsExplicitRepair(t *testing.T) {
	engine, now := newReliabilityHarness()
	completeOutcome(t, engine, AttemptOutcome{StatusCode: http.StatusUnauthorized})
	*now = now.Add(time.Hour)
	_, snapshot, err := engine.ProjectCandidate(requirement(), eligibleCandidate())
	if err != nil || !snapshot.RepairRequired || snapshot.Breaker.State != CircuitOpen {
		t.Fatalf("auth failure recovered implicitly: snapshot=%#v err=%v", snapshot, err)
	}
	if err := engine.ClearRepair(requirement(), eligibleCandidate()); err != nil {
		t.Fatal(err)
	}
	permit, err := engine.BeginAttempt(requirement(), eligibleCandidate())
	if err != nil || !permit.halfOpen {
		t.Fatalf("repair probe unavailable: permit=%#v err=%v", permit, err)
	}
}

func TestReliabilityRateWindowRetryAndParsing(t *testing.T) {
	engine, now := newReliabilityHarness()
	completeOutcome(t, engine, AttemptOutcome{StatusCode: http.StatusTooManyRequests, RetryAfter: 20 * time.Second})
	_, snapshot, err := engine.ProjectCandidate(requirement(), eligibleCandidate())
	if err != nil || snapshot.Rate.Available || snapshot.Rate.NextAvailableAt.Sub(*now) != 2*time.Second {
		t.Fatalf("rate window was not capped: snapshot=%#v err=%v", snapshot, err)
	}
	if _, err := engine.BeginAttempt(requirement(), eligibleCandidate()); !errors.Is(err, ErrRateWindowClosed) {
		t.Fatalf("rate window permit error=%v", err)
	}
	if delay, ok := ParseRetryAfter("3", *now); !ok || delay != 3*time.Second {
		t.Fatalf("seconds Retry-After=%v ok=%v", delay, ok)
	}
	if delay, ok := ParseRetryAfter(now.Add(4*time.Second).Format(http.TimeFormat), *now); !ok || delay != 4*time.Second {
		t.Fatalf("date Retry-After=%v ok=%v", delay, ok)
	}
	if engine.RetryDelay(1, 0) != 125*time.Millisecond || engine.RetryDelay(3, 30*time.Second) != 2*time.Second {
		t.Fatal("bounded jitter/backoff contract changed")
	}
}

func TestReliabilityAuthorizationAndVisibleRouteLock(t *testing.T) {
	engine, _ := newReliabilityHarness()
	candidate := eligibleCandidate()
	candidate.OwnerUserID = "user-b"
	if _, _, err := engine.ProjectCandidate(requirement(), candidate); !errors.Is(err, ErrRouteUnauthorized) {
		t.Fatalf("cross-user route error=%v", err)
	}
	candidate = eligibleCandidate()
	candidate.CredentialKind = CredentialPersonalSubscription
	if _, _, err := engine.ProjectCandidate(requirement(), candidate); !errors.Is(err, ErrRouteUnauthorized) {
		t.Fatalf("subscription route error=%v", err)
	}

	execution := &RouteExecution{}
	if _, err := execution.Begin("route-a"); err != nil {
		t.Fatal(err)
	}
	if err := execution.MarkVisible("route-a"); err != nil {
		t.Fatal(err)
	}
	if execution.CanRetry(engine, AttemptOutcome{StatusCode: http.StatusBadGateway}) {
		t.Fatal("visible output allowed retry")
	}
	if _, err := execution.Begin("route-b"); !errors.Is(err, ErrRouteLocked) {
		t.Fatalf("visible route switch error=%v", err)
	}
	requirement := execution.Requirement(requirement())
	if !requirement.StreamLocked || requirement.LockedRouteID != "route-a" {
		t.Fatalf("route execution projection=%#v", requirement)
	}
}

func TestReliabilityPermitIsSingleUse(t *testing.T) {
	engine, _ := newReliabilityHarness()
	permit, err := engine.BeginAttempt(requirement(), eligibleCandidate())
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.CompleteAttempt(permit, AttemptOutcome{StatusCode: http.StatusOK}); err != nil {
		t.Fatal(err)
	}
	if err := engine.CompleteAttempt(permit, AttemptOutcome{StatusCode: http.StatusOK}); !errors.Is(err, ErrAttemptConsumed) {
		t.Fatalf("replayed permit error=%v", err)
	}
}
