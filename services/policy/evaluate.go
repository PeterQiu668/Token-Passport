package policy

import (
	"sort"
	"strconv"
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

func Evaluate(requirement Requirement, candidates []Candidate, scorer Scorer, now time.Time) Decision {
	if scorer == nil {
		scorer = DefaultScorer{}
	}
	decision := Decision{Attempt: requirement.Attempt, StreamLocked: requirement.StreamLocked}
	if requirement.StreamLocked {
		for _, candidate := range candidates {
			if candidate.ID == requirement.LockedRouteID {
				reasons := reject(requirement, candidate, map[string]bool{}, now)
				decision.Evaluations = append(decision.Evaluations, CandidateEvaluation{Candidate: candidate, Eligible: len(reasons) == 0, Rejections: reasons})
				if len(reasons) == 0 {
					copy := candidate
					decision.Selected = &copy
					return decision
				}
				break
			}
		}
		decision.Error = &canonical.PassportError{Code: canonical.ErrStreamInterrupted, Message: "route is locked after visible output", RequestID: requirement.RequestID, Retryable: false}
		return decision
	}
	excluded := make(map[string]bool, len(requirement.ExcludedCandidateIDs))
	for _, id := range requirement.ExcludedCandidateIDs {
		excluded[id] = true
	}
	for _, candidate := range candidates {
		reasons := reject(requirement, candidate, excluded, now)
		evaluation := CandidateEvaluation{Candidate: candidate, Eligible: len(reasons) == 0, Rejections: reasons}
		if evaluation.Eligible {
			capacity := 100
			dimension := Dimension("")
			if candidate.Quota != nil {
				dimension = candidate.Quota.Dimension
				available := candidate.Quota.Available()
				if candidate.Quota.Remaining > 0 {
					capacity = ratioPercent(available, candidate.Quota.Remaining)
				}
			}
			evaluation.Score = scorer.Score(ScoreInput{Candidate: candidate, CapacityPercent: capacity, CapacityDimension: dimension, RequiredContext: requirement.RequiredContext})
			decision.Ranked = append(decision.Ranked, RankedCandidate{Candidate: candidate, Score: evaluation.Score})
		}
		decision.Evaluations = append(decision.Evaluations, evaluation)
	}
	sort.SliceStable(decision.Ranked, func(i, j int) bool { return decision.Ranked[i].Score.Total > decision.Ranked[j].Score.Total })
	if len(decision.Ranked) == 0 {
		decision.Error = &canonical.PassportError{Code: canonical.ErrFreeCapacityUnavailable, Message: "no owner-scoped zero-cost candidate satisfies the request", RequestID: requirement.RequestID, Retryable: true}
		return decision
	}
	selected := decision.Ranked[0].Candidate
	decision.Selected = &selected
	return decision
}

func reject(r Requirement, c Candidate, excluded map[string]bool, now time.Time) []Reason {
	var reasons []Reason
	add := func(code ReasonCode, message string) { reasons = append(reasons, Reason{Code: code, Message: message}) }
	if c.ID == "" || c.ConnectionID == "" || c.ProviderID == "" || c.Model == "" {
		add(ReasonInvalidCandidate, "candidate identity is incomplete")
	}
	if excluded[c.ID] {
		add(ReasonRetryExcluded, "candidate was already attempted")
	}
	if c.TenantID != r.TenantID {
		add(ReasonTenantMismatch, "candidate belongs to another tenant")
	}
	if c.OwnerUserID != r.UserID && c.Ownership != OwnershipOrganization {
		add(ReasonOwnerMismatch, "candidate belongs to another user")
	}
	if c.PersonalOnly && c.OwnerUserID != r.UserID {
		add(ReasonPersonalOnly, "personal-only credential cannot serve another user")
	}
	if c.CredentialKind == CredentialPersonalSubscription || c.Pooled || c.PoolingAllowed {
		add(ReasonPoolingForbidden, "consumer subscriptions and pooled credentials are forbidden")
	}
	if !c.Verified {
		add(ReasonCredentialUnverified, "connection is not verified")
	}
	if !c.Enabled {
		add(ReasonCandidateDisabled, "candidate is disabled")
	}
	for _, capability := range r.RequiredCapabilities {
		switch c.Capabilities[capability] {
		case CapabilitySupported:
		case CapabilityEmulated:
			if r.StrictCapabilities {
				add(ReasonCapabilityEmulatedStrict, "strict mode rejects emulated capability")
			}
		case CapabilityUnsupported:
			add(ReasonCapabilityUnsupported, "required capability is unsupported")
		default:
			add(ReasonCapabilityUnknown, "required capability is unknown")
		}
	}
	if c.TrainingDataUse == TrainingYes {
		add(ReasonTrainingForbidden, "provider may train on request data")
	}
	if c.TrainingDataUse == TrainingUnknown {
		add(ReasonTrainingUnknown, "training policy is unknown")
	}
	if len(r.AllowedRegions) > 0 {
		if c.Region == "" || c.Region == "unknown" {
			add(ReasonRegionUnknown, "provider region is unknown")
		} else if !contains(r.AllowedRegions, c.Region) {
			add(ReasonRegionNotAllowed, "provider region is outside allowlist")
		}
	}
	if c.EstimatedCostMicrounits != 0 || c.CostMode == CostPaid {
		add(ReasonPaidCost, "candidate can charge for this request")
	}
	if c.CostMode == CostUnknown {
		add(ReasonUnknownCost, "candidate cost cannot be proven zero")
	}
	if c.CostMode != CostGuaranteedFree && c.CostMode != CostFreeUntilThreshold {
		add(ReasonCostNotGuaranteedFree, "candidate is not guaranteed free")
	}
	if c.Quota == nil {
		add(ReasonQuotaMissing, "quota evidence is missing")
	} else {
		q := c.Quota
		if !q.ValidUntil.IsZero() && !now.Before(q.ValidUntil) {
			add(ReasonQuotaExpired, "quota evidence has expired")
		}
		if q.Confidence == ConfidenceEstimated || q.Confidence == ConfidenceUnknown {
			add(ReasonQuotaUntrusted, "quota evidence is not trusted")
		}
		estimate, ok := r.UsageEstimates[q.Dimension]
		if !ok || estimate <= 0 {
			add(ReasonQuotaEstimateMissing, "usage estimate for quota dimension is missing")
		} else {
			available := q.Available()
			if available <= 0 {
				add(ReasonQuotaExhausted, "quota is exhausted")
			} else if available*SafetyMarginNumerator/SafetyMarginDenominator < estimate {
				add(ReasonSafetyMarginInsufficient, "quota is below the 0.9 safety margin")
			}
		}
	}
	if !c.Rate.Known {
		add(ReasonRateStateUnknown, "rate state is unknown")
	} else if !c.Rate.Available {
		add(ReasonRateLimited, "provider rate window is unavailable")
	}
	switch c.Breaker.State {
	case CircuitClosed:
	case CircuitHalfOpen:
		if !c.Breaker.ProbeAvailable {
			add(ReasonHalfOpenProbeUnavailable, "circuit probe is unavailable")
		}
	case CircuitOpen:
		add(ReasonCircuitOpen, "circuit is open")
	default:
		add(ReasonCircuitStateUnknown, "circuit state is unknown")
	}
	if r.RequiredContext > 0 && c.ContextWindow < r.RequiredContext {
		reasons = append(reasons, Reason{Code: ReasonCapabilityUnsupported, Message: "context window is too small", Required: strconv.FormatInt(r.RequiredContext, 10), Actual: strconv.FormatInt(c.ContextWindow, 10)})
	}
	return reasons
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

type AttemptResult struct {
	StatusCode    int
	TimedOut      bool
	VisibleOutput bool
}

func CanRetry(attempt int, result AttemptResult) bool {
	if attempt >= MaximumAttempts || result.VisibleOutput {
		return false
	}
	if result.StatusCode == 400 || result.StatusCode == 401 {
		return false
	}
	return result.TimedOut || result.StatusCode == 429 || result.StatusCode >= 500
}
