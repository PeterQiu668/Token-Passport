package policy

import (
	"testing"
	"time"
)

func eligibleCandidate() Candidate {
	return Candidate{
		ID: "route-a", ProviderID: "mock-free", ConnectionID: "conn-a", Model: "mock-free-chat", TargetURL: "http://mock-provider:8090/v1/chat/completions",
		TenantID: "tenant-a", OwnerUserID: "user-a", Ownership: OwnershipUser, CredentialKind: CredentialAPIKey, PersonalOnly: true, Verified: true, Enabled: true,
		Capabilities:    map[Capability]CapabilityState{CapabilityText: CapabilitySupported, CapabilityTools: CapabilitySupported, CapabilityStreaming: CapabilitySupported},
		TrainingDataUse: TrainingNo, Region: "local", CostMode: CostGuaranteedFree, Quota: &Quota{Dimension: DimensionTokens, Remaining: 1000, Confidence: ConfidenceMeasured},
		Rate: RateLimitState{Known: true, Available: true}, Breaker: BreakerState{State: CircuitClosed}, QualityPercent: 80, HealthPercent: 100, LatencyMS: 10, ContextWindow: 32768, StabilityPercent: 95,
	}
}

func requirement() Requirement {
	return Requirement{RequestID: "req-a", TenantID: "tenant-a", UserID: "user-a", RequiredCapabilities: []Capability{CapabilityText}, UsageEstimates: map[Dimension]int64{DimensionTokens: 100}, RequiredContext: 4096, StrictCapabilities: true, Attempt: 1}
}

func TestEvaluateSelectsOwnerScopedFreeCandidate(t *testing.T) {
	d := Evaluate(requirement(), []Candidate{eligibleCandidate()}, nil, time.Now())
	if d.Selected == nil || d.Selected.ID != "route-a" || d.Error != nil {
		t.Fatalf("unexpected decision: %#v", d)
	}
}

func TestEvaluateHardFiltersReleaseZeroBoundaries(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Candidate)
		reason ReasonCode
	}{
		{"other-owner", func(c *Candidate) { c.OwnerUserID = "user-b" }, ReasonOwnerMismatch},
		{"subscription", func(c *Candidate) { c.CredentialKind = CredentialPersonalSubscription }, ReasonPoolingForbidden},
		{"paid", func(c *Candidate) { c.CostMode = CostPaid; c.EstimatedCostMicrounits = 1 }, ReasonPaidCost},
		{"unknown-cost", func(c *Candidate) { c.CostMode = CostUnknown }, ReasonUnknownCost},
		{"training", func(c *Candidate) { c.TrainingDataUse = TrainingYes }, ReasonTrainingForbidden},
		{"capability", func(c *Candidate) { c.Capabilities[CapabilityText] = CapabilityUnsupported }, ReasonCapabilityUnsupported},
		{"breaker", func(c *Candidate) { c.Breaker.State = CircuitOpen }, ReasonCircuitOpen},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := eligibleCandidate()
			tt.mutate(&c)
			d := Evaluate(requirement(), []Candidate{c}, nil, time.Now())
			if d.Selected != nil || d.Error == nil {
				t.Fatalf("candidate was not rejected")
			}
			found := false
			for _, r := range d.Evaluations[0].Rejections {
				if r.Code == tt.reason {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing reason %s: %#v", tt.reason, d.Evaluations[0].Rejections)
			}
		})
	}
}

func TestSafetyMarginAndDimension(t *testing.T) {
	c := eligibleCandidate()
	c.Quota.Remaining = 100
	r := requirement()
	r.UsageEstimates = map[Dimension]int64{DimensionTokens: 91}
	d := Evaluate(r, []Candidate{c}, nil, time.Now())
	if d.Selected != nil {
		t.Fatal("0.9 safety margin was bypassed")
	}
	r.UsageEstimates = map[Dimension]int64{DimensionRequests: 1}
	d = Evaluate(r, []Candidate{c}, nil, time.Now())
	if d.Selected != nil {
		t.Fatal("cross-dimension estimate was accepted")
	}
}

func TestStreamLockAndRetryBoundaries(t *testing.T) {
	r := requirement()
	r.StreamLocked = true
	r.LockedRouteID = "route-a"
	d := Evaluate(r, []Candidate{eligibleCandidate()}, nil, time.Now())
	if d.Selected == nil {
		t.Fatal("locked route was lost")
	}
	r.LockedRouteID = "other"
	d = Evaluate(r, []Candidate{eligibleCandidate()}, nil, time.Now())
	if d.Error == nil {
		t.Fatal("locked stream switched route")
	}
	if CanRetry(1, AttemptResult{StatusCode: 401}) || CanRetry(1, AttemptResult{StatusCode: 500, VisibleOutput: true}) || CanRetry(3, AttemptResult{StatusCode: 429}) {
		t.Fatal("forbidden retry allowed")
	}
	if !CanRetry(1, AttemptResult{StatusCode: 429}) || !CanRetry(1, AttemptResult{TimedOut: true}) {
		t.Fatal("bounded retry rejected")
	}
}
