package policy

import (
	cryptorand "crypto/rand"
	"errors"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrRouteUnauthorized  = errors.New("route is outside the caller authorization boundary")
	ErrCircuitUnavailable = errors.New("route circuit is unavailable")
	ErrRateWindowClosed   = errors.New("route rate window is unavailable")
	ErrRouteLocked        = errors.New("route is locked after visible output")
	ErrAttemptConsumed    = errors.New("attempt permit is invalid or already consumed")
)

// ReliabilityConfig controls a local connection/model state machine. Callers
// can inject a clock and jitter function for deterministic verification.
type ReliabilityConfig struct {
	FailureThreshold int
	OpenDuration     time.Duration
	BaseBackoff      time.Duration
	MaxBackoff       time.Duration
	MaxRetryAfter    time.Duration
	FailurePenalty   int
	RatePenalty      int
	SuccessRecovery  int
	Now              func() time.Time
	Jitter           func(time.Duration) time.Duration
}

func DefaultReliabilityConfig() ReliabilityConfig {
	return ReliabilityConfig{
		FailureThreshold: 3,
		OpenDuration:     30 * time.Second,
		BaseBackoff:      200 * time.Millisecond,
		MaxBackoff:       30 * time.Second,
		MaxRetryAfter:    30 * time.Second,
		FailurePenalty:   25,
		RatePenalty:      10,
		SuccessRecovery:  10,
		Now:              time.Now,
		Jitter: func(max time.Duration) time.Duration {
			if max <= 0 {
				return 0
			}
			value, err := cryptorand.Int(cryptorand.Reader, big.NewInt(int64(max)+1))
			if err != nil {
				return max / 2
			}
			return time.Duration(value.Int64())
		},
	}
}

type reliabilityKey struct {
	TenantID     string
	ConnectionID string
	Model        string
}

type routeReliability struct {
	state               CircuitState
	consecutiveFailures int
	openUntil           time.Time
	probeInFlight       bool
	repairRequired      bool
	rateLimitedUntil    time.Time
	healthPercent       int
}

type activeAttempt struct {
	key      reliabilityKey
	halfOpen bool
}

// ReliabilityEngine stores no credentials. A process-wide instance should be
// backed by shared storage before claiming cross-replica circuit consistency.
type ReliabilityEngine struct {
	mu     sync.Mutex
	config ReliabilityConfig
	routes map[reliabilityKey]*routeReliability
	active map[uint64]activeAttempt
	nextID uint64
}

type ReliabilitySnapshot struct {
	Breaker        BreakerState
	Rate           RateLimitState
	HealthPercent  int
	RepairRequired bool
}

type AttemptPermit struct {
	id       uint64
	key      reliabilityKey
	halfOpen bool
}

type AttemptOutcome struct {
	StatusCode    int
	TimedOut      bool
	VisibleOutput bool
	RetryAfter    time.Duration
}

func NewReliabilityEngine(config ReliabilityConfig) *ReliabilityEngine {
	config = normalizeReliabilityConfig(config)
	return &ReliabilityEngine{
		config: config,
		routes: make(map[reliabilityKey]*routeReliability),
		active: make(map[uint64]activeAttempt),
	}
}

func normalizeReliabilityConfig(config ReliabilityConfig) ReliabilityConfig {
	defaults := DefaultReliabilityConfig()
	if config.FailureThreshold <= 0 {
		config.FailureThreshold = defaults.FailureThreshold
	}
	if config.OpenDuration <= 0 {
		config.OpenDuration = defaults.OpenDuration
	}
	if config.BaseBackoff <= 0 {
		config.BaseBackoff = defaults.BaseBackoff
	}
	if config.MaxBackoff < config.BaseBackoff {
		config.MaxBackoff = defaults.MaxBackoff
	}
	if config.MaxRetryAfter <= 0 || config.MaxRetryAfter > config.MaxBackoff {
		config.MaxRetryAfter = config.MaxBackoff
	}
	if config.FailurePenalty <= 0 {
		config.FailurePenalty = defaults.FailurePenalty
	}
	if config.RatePenalty <= 0 {
		config.RatePenalty = defaults.RatePenalty
	}
	if config.SuccessRecovery <= 0 {
		config.SuccessRecovery = defaults.SuccessRecovery
	}
	if config.Now == nil {
		config.Now = defaults.Now
	}
	if config.Jitter == nil {
		config.Jitter = defaults.Jitter
	}
	return config
}

func reliabilityRouteKey(requirement Requirement, candidate Candidate) (reliabilityKey, error) {
	if candidate.TenantID == "" || candidate.ConnectionID == "" || candidate.Model == "" ||
		candidate.TenantID != requirement.TenantID || !candidate.Verified || !candidate.Enabled ||
		candidate.Pooled || candidate.PoolingAllowed || candidate.CredentialKind == CredentialPersonalSubscription {
		return reliabilityKey{}, ErrRouteUnauthorized
	}

	switch candidate.Ownership {
	case OwnershipUser:
		if candidate.OwnerUserID != requirement.UserID || candidate.CredentialKind != CredentialAPIKey {
			return reliabilityKey{}, ErrRouteUnauthorized
		}
	case OwnershipOrganization:
		if candidate.PersonalOnly || candidate.CredentialKind != CredentialOrganizationAPIKey {
			return reliabilityKey{}, ErrRouteUnauthorized
		}
	default:
		return reliabilityKey{}, ErrRouteUnauthorized
	}

	return reliabilityKey{TenantID: candidate.TenantID, ConnectionID: candidate.ConnectionID, Model: candidate.Model}, nil
}

func (engine *ReliabilityEngine) routeLocked(key reliabilityKey) *routeReliability {
	route := engine.routes[key]
	if route == nil {
		route = &routeReliability{state: CircuitClosed, healthPercent: 100}
		engine.routes[key] = route
	}
	return route
}

func (engine *ReliabilityEngine) advanceLocked(route *routeReliability, now time.Time) {
	if route.state == CircuitOpen && !route.repairRequired && !now.Before(route.openUntil) {
		route.state = CircuitHalfOpen
		route.probeInFlight = false
	}
}

// ProjectCandidate applies current breaker, rate-limit and health knowledge to
// an immutable policy candidate before Evaluate is called.
func (engine *ReliabilityEngine) ProjectCandidate(requirement Requirement, candidate Candidate) (Candidate, ReliabilitySnapshot, error) {
	key, err := reliabilityRouteKey(requirement, candidate)
	if err != nil {
		return candidate, ReliabilitySnapshot{}, err
	}

	engine.mu.Lock()
	defer engine.mu.Unlock()
	now := engine.config.Now()
	route := engine.routeLocked(key)
	engine.advanceLocked(route, now)
	snapshot := engine.snapshotLocked(route, now)
	candidate.Breaker = snapshot.Breaker
	candidate.Rate = snapshot.Rate
	if candidate.HealthPercent <= 0 || snapshot.HealthPercent < candidate.HealthPercent {
		candidate.HealthPercent = snapshot.HealthPercent
	}
	return candidate, snapshot, nil
}

func (engine *ReliabilityEngine) snapshotLocked(route *routeReliability, now time.Time) ReliabilitySnapshot {
	rate := RateLimitState{Known: true, Available: true}
	if now.Before(route.rateLimitedUntil) {
		rate.Available = false
		rate.NextAvailableAt = route.rateLimitedUntil
	}
	breaker := BreakerState{State: route.state}
	if route.state == CircuitHalfOpen {
		breaker.ProbeAvailable = !route.probeInFlight
	}
	return ReliabilitySnapshot{
		Breaker:        breaker,
		Rate:           rate,
		HealthPercent:  route.healthPercent,
		RepairRequired: route.repairRequired,
	}
}

// BeginAttempt atomically reserves a half-open probe when required.
func (engine *ReliabilityEngine) BeginAttempt(requirement Requirement, candidate Candidate) (AttemptPermit, error) {
	key, err := reliabilityRouteKey(requirement, candidate)
	if err != nil {
		return AttemptPermit{}, err
	}

	engine.mu.Lock()
	defer engine.mu.Unlock()
	now := engine.config.Now()
	route := engine.routeLocked(key)
	engine.advanceLocked(route, now)
	if now.Before(route.rateLimitedUntil) {
		return AttemptPermit{}, ErrRateWindowClosed
	}
	halfOpen := false
	switch route.state {
	case CircuitClosed:
	case CircuitHalfOpen:
		if route.probeInFlight {
			return AttemptPermit{}, ErrCircuitUnavailable
		}
		route.probeInFlight = true
		halfOpen = true
	default:
		return AttemptPermit{}, ErrCircuitUnavailable
	}

	engine.nextID++
	permit := AttemptPermit{id: engine.nextID, key: key, halfOpen: halfOpen}
	engine.active[permit.id] = activeAttempt{key: key, halfOpen: halfOpen}
	return permit, nil
}

func (engine *ReliabilityEngine) CompleteAttempt(permit AttemptPermit, outcome AttemptOutcome) error {
	engine.mu.Lock()
	defer engine.mu.Unlock()
	active, ok := engine.active[permit.id]
	if !ok || active.key != permit.key || active.halfOpen != permit.halfOpen {
		return ErrAttemptConsumed
	}
	delete(engine.active, permit.id)

	now := engine.config.Now()
	route := engine.routeLocked(active.key)
	if active.halfOpen {
		route.probeInFlight = false
	}

	switch {
	case outcome.StatusCode == http.StatusUnauthorized || outcome.StatusCode == http.StatusForbidden:
		route.repairRequired = true
		route.state = CircuitOpen
		route.openUntil = time.Time{}
		route.healthPercent = 0
	case outcome.StatusCode == http.StatusTooManyRequests:
		delay := engine.boundRetryAfter(outcome.RetryAfter)
		route.rateLimitedUntil = now.Add(delay)
		route.healthPercent = clampHealth(route.healthPercent - engine.config.RatePenalty)
		if active.halfOpen {
			engine.openLocked(route, now)
		}
	case outcome.TimedOut || outcome.StatusCode >= 500:
		route.healthPercent = clampHealth(route.healthPercent - engine.config.FailurePenalty)
		route.consecutiveFailures++
		if active.halfOpen || route.consecutiveFailures >= engine.config.FailureThreshold {
			engine.openLocked(route, now)
		}
	case outcome.StatusCode >= 200 && outcome.StatusCode < 400:
		route.state = CircuitClosed
		route.consecutiveFailures = 0
		route.openUntil = time.Time{}
		route.rateLimitedUntil = time.Time{}
		route.healthPercent = clampHealth(route.healthPercent + engine.config.SuccessRecovery)
	}
	return nil
}

func (engine *ReliabilityEngine) openLocked(route *routeReliability, now time.Time) {
	route.state = CircuitOpen
	route.openUntil = now.Add(engine.config.OpenDuration)
	route.probeInFlight = false
}

func (engine *ReliabilityEngine) boundRetryAfter(delay time.Duration) time.Duration {
	if delay <= 0 {
		delay = engine.config.BaseBackoff
	}
	if delay > engine.config.MaxRetryAfter {
		delay = engine.config.MaxRetryAfter
	}
	return delay
}

// ClearRepair is intentionally explicit; authentication failures never recover
// merely because time passed.
func (engine *ReliabilityEngine) ClearRepair(requirement Requirement, candidate Candidate) error {
	key, err := reliabilityRouteKey(requirement, candidate)
	if err != nil {
		return err
	}
	engine.mu.Lock()
	defer engine.mu.Unlock()
	route := engine.routeLocked(key)
	route.repairRequired = false
	route.state = CircuitHalfOpen
	route.probeInFlight = false
	route.openUntil = time.Time{}
	return nil
}

func (engine *ReliabilityEngine) ShouldRetry(attempt int, outcome AttemptOutcome) bool {
	if attempt >= MaximumAttempts || outcome.VisibleOutput {
		return false
	}
	if outcome.StatusCode == http.StatusBadRequest || outcome.StatusCode == http.StatusUnauthorized || outcome.StatusCode == http.StatusForbidden {
		return false
	}
	return outcome.TimedOut || outcome.StatusCode == http.StatusTooManyRequests || outcome.StatusCode >= 500
}

// RetryDelay returns a bounded exponential delay with bounded jitter. A learned
// Retry-After value is treated as the minimum, within the configured hard cap.
func (engine *ReliabilityEngine) RetryDelay(attempt int, retryAfter time.Duration) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := engine.config.BaseBackoff
	for n := 1; n < attempt && delay < engine.config.MaxBackoff; n++ {
		if delay > engine.config.MaxBackoff/2 {
			delay = engine.config.MaxBackoff
			break
		}
		delay *= 2
	}
	jitterRoom := delay / 2
	if delay+jitterRoom > engine.config.MaxBackoff {
		jitterRoom = engine.config.MaxBackoff - delay
	}
	jitter := engine.config.Jitter(jitterRoom)
	if jitter < 0 {
		jitter = 0
	}
	if jitter > jitterRoom {
		jitter = jitterRoom
	}
	delay += jitter
	learned := engine.boundRetryAfter(retryAfter)
	if retryAfter > 0 && learned > delay {
		delay = learned
	}
	return delay
}

func ParseRetryAfter(value string, now time.Time) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds < 0 {
			return 0, false
		}
		return time.Duration(seconds) * time.Second, true
	}
	when, err := http.ParseTime(value)
	if err != nil || !when.After(now) {
		return 0, false
	}
	return when.Sub(now), true
}

func clampHealth(value int) int {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

// RouteExecution is a per-request state machine. Once output becomes visible,
// the route is locked and no retry or fallback can be started.
type RouteExecution struct {
	mu            sync.Mutex
	attempts      int
	currentRoute  string
	lockedRoute   string
	visibleOutput bool
}

func (execution *RouteExecution) Begin(routeID string) (int, error) {
	execution.mu.Lock()
	defer execution.mu.Unlock()
	if routeID == "" || execution.visibleOutput || (execution.lockedRoute != "" && routeID != execution.lockedRoute) {
		return execution.attempts, ErrRouteLocked
	}
	if execution.attempts >= MaximumAttempts {
		return execution.attempts, ErrAttemptConsumed
	}
	execution.attempts++
	execution.currentRoute = routeID
	return execution.attempts, nil
}

func (execution *RouteExecution) MarkVisible(routeID string) error {
	execution.mu.Lock()
	defer execution.mu.Unlock()
	if routeID == "" || routeID != execution.currentRoute {
		return ErrRouteLocked
	}
	execution.visibleOutput = true
	execution.lockedRoute = routeID
	return nil
}

func (execution *RouteExecution) Requirement(base Requirement) Requirement {
	execution.mu.Lock()
	defer execution.mu.Unlock()
	base.Attempt = execution.attempts
	base.StreamLocked = execution.visibleOutput
	base.LockedRouteID = execution.lockedRoute
	return base
}

func (execution *RouteExecution) CanRetry(engine *ReliabilityEngine, outcome AttemptOutcome) bool {
	execution.mu.Lock()
	attempts := execution.attempts
	visible := execution.visibleOutput
	execution.mu.Unlock()
	outcome.VisibleOutput = outcome.VisibleOutput || visible
	return engine.ShouldRetry(attempts, outcome)
}
