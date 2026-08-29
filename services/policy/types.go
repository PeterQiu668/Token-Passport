package policy

import (
	"time"

	"github.com/workbuddy/token-passport/pkg/canonical"
)

const (
	SafetyMarginNumerator   int64 = 9
	SafetyMarginDenominator int64 = 10
	MaximumAttempts               = 3
)

type Capability string

const (
	CapabilityText          Capability = "text"
	CapabilityImageInput    Capability = "image_input"
	CapabilityAudioInput    Capability = "audio_input"
	CapabilityTools         Capability = "tools"
	CapabilityParallelTools Capability = "parallel_tools"
	CapabilityJSONSchema    Capability = "json_schema"
	CapabilityStreaming     Capability = "streaming"
	CapabilityReasoning     Capability = "reasoning"
)

type CapabilityState string

const (
	CapabilitySupported   CapabilityState = "supported"
	CapabilityEmulated    CapabilityState = "emulated"
	CapabilityUnsupported CapabilityState = "unsupported"
	CapabilityUnknown     CapabilityState = "unknown"
)

type OwnershipScope string

const (
	OwnershipUser         OwnershipScope = "user"
	OwnershipOrganization OwnershipScope = "organization"
)

type CredentialKind string

const (
	CredentialAPIKey               CredentialKind = "api_key"
	CredentialOrganizationAPIKey   CredentialKind = "organization_api_key"
	CredentialPersonalSubscription CredentialKind = "personal_subscription"
)

type TrainingUse string

const (
	TrainingNo      TrainingUse = "no"
	TrainingYes     TrainingUse = "yes"
	TrainingUnknown TrainingUse = "unknown"
)

type CostMode string

const (
	CostGuaranteedFree     CostMode = "guaranteed_free"
	CostFreeGuaranteed              = CostGuaranteedFree
	CostFreeUntilThreshold CostMode = "free_until_threshold"
	CostPaid               CostMode = "paid"
	CostUnknown            CostMode = "unknown"
)

type QuotaConfidence string

const (
	ConfidenceMeasured       QuotaConfidence = "measured"
	ConfidenceHeaderReported QuotaConfidence = "header_reported"
	ConfidenceDocumented     QuotaConfidence = "documented"
	ConfidenceEstimated      QuotaConfidence = "estimated"
	ConfidenceUnknown        QuotaConfidence = "unknown"
)

type Dimension string

const (
	DimensionTokens     Dimension = "tokens"
	DimensionRequests   Dimension = "requests"
	DimensionNeurons    Dimension = "neurons"
	DimensionCharacters Dimension = "characters"
	DimensionSeconds    Dimension = "seconds"
	DimensionImages     Dimension = "images"
	DimensionMinutes    Dimension = "minutes"
)

type CircuitState string

const (
	CircuitClosed   CircuitState = "closed"
	CircuitOpen     CircuitState = "open"
	CircuitHalfOpen CircuitState = "half_open"
	CircuitUnknown  CircuitState = "unknown"
)

type Quota struct {
	Dimension  Dimension       `json:"dimension"`
	Remaining  int64           `json:"remaining"`
	Reserved   int64           `json:"reserved"`
	Confidence QuotaConfidence `json:"confidence"`
	ValidUntil time.Time       `json:"valid_until,omitempty"`
}

func (q Quota) Available() int64 {
	if q.Reserved >= q.Remaining {
		return 0
	}
	return q.Remaining - q.Reserved
}

type RateLimitState struct {
	Known           bool      `json:"known"`
	Available       bool      `json:"available"`
	NextAvailableAt time.Time `json:"next_available_at,omitempty"`
}

type BreakerState struct {
	State          CircuitState `json:"state"`
	ProbeAvailable bool         `json:"probe_available,omitempty"`
}

// Candidate is an immutable routing snapshot. It never contains raw credentials.
type Candidate struct {
	ID                      string                         `json:"id"`
	ProviderID              string                         `json:"provider_id"`
	ConnectionID            string                         `json:"connection_id"`
	Model                   string                         `json:"model"`
	TargetURL               string                         `json:"target_url,omitempty"`
	CredentialGrant         string                         `json:"credential_grant,omitempty"`
	ReservationID           string                         `json:"reservation_id,omitempty"`
	TenantID                string                         `json:"tenant_id"`
	OwnerUserID             string                         `json:"owner_user_id"`
	Ownership               OwnershipScope                 `json:"ownership"`
	CredentialKind          CredentialKind                 `json:"credential_kind"`
	PersonalOnly            bool                           `json:"personal_only"`
	Pooled                  bool                           `json:"pooled"`
	PoolingAllowed          bool                           `json:"pooling_allowed"`
	Verified                bool                           `json:"verified"`
	Enabled                 bool                           `json:"enabled"`
	Capabilities            map[Capability]CapabilityState `json:"capabilities"`
	TrainingDataUse         TrainingUse                    `json:"training_data_use"`
	Region                  string                         `json:"region"`
	CostMode                CostMode                       `json:"cost_mode"`
	EstimatedCostMicrounits int64                          `json:"estimated_cost_microunits"`
	Quota                   *Quota                         `json:"quota,omitempty"`
	Rate                    RateLimitState                 `json:"rate"`
	Breaker                 BreakerState                   `json:"breaker"`
	QualityPercent          int                            `json:"quality_percent"`
	HealthPercent           int                            `json:"health_percent"`
	LatencyMS               int64                          `json:"latency_ms"`
	ContextWindow           int64                          `json:"context_window"`
	StabilityPercent        int                            `json:"stability_percent"`
}

// Requirement is the fail-closed policy contract for one routing attempt.
type Requirement struct {
	RequestID            string              `json:"request_id"`
	TenantID             string              `json:"tenant_id"`
	UserID               string              `json:"user_id"`
	RequiredCapabilities []Capability        `json:"required_capabilities"`
	UsageEstimates       map[Dimension]int64 `json:"usage_estimates"`
	RequiredContext      int64               `json:"required_context"`
	AllowedRegions       []string            `json:"allowed_regions,omitempty"`
	StrictCapabilities   bool                `json:"strict_capabilities"`
	ExcludedCandidateIDs []string            `json:"excluded_candidate_ids,omitempty"`
	Attempt              int                 `json:"attempt"`
	StreamLocked         bool                `json:"stream_locked"`
	LockedRouteID        string              `json:"locked_route_id,omitempty"`
}

type ReasonCode string

const (
	ReasonInvalidCandidate         ReasonCode = "invalid_candidate"
	ReasonTenantMismatch           ReasonCode = "tenant_mismatch"
	ReasonOwnerMismatch            ReasonCode = "owner_mismatch"
	ReasonPersonalOnly             ReasonCode = "personal_only_other_user_forbidden"
	ReasonPoolingForbidden         ReasonCode = "pooling_forbidden"
	ReasonCredentialUnverified     ReasonCode = "credential_unverified"
	ReasonCandidateDisabled        ReasonCode = "candidate_disabled"
	ReasonCapabilityEmulatedStrict ReasonCode = "capability_emulated_in_strict_mode"
	ReasonCapabilityUnsupported    ReasonCode = "capability_unsupported"
	ReasonCapabilityUnknown        ReasonCode = "capability_unknown"
	ReasonTrainingForbidden        ReasonCode = "training_use_forbidden"
	ReasonTrainingUnknown          ReasonCode = "training_use_unknown"
	ReasonRegionNotAllowed         ReasonCode = "region_not_allowed"
	ReasonRegionUnknown            ReasonCode = "region_unknown"
	ReasonPaidCost                 ReasonCode = "paid_cost_forbidden"
	ReasonUnknownCost              ReasonCode = "unknown_cost_forbidden"
	ReasonCostNotGuaranteedFree    ReasonCode = "cost_not_guaranteed_free"
	ReasonQuotaMissing             ReasonCode = "quota_missing"
	ReasonQuotaExpired             ReasonCode = "quota_expired"
	ReasonQuotaUntrusted           ReasonCode = "quota_confidence_untrusted"
	ReasonQuotaEstimateMissing     ReasonCode = "quota_estimate_missing"
	ReasonQuotaExhausted           ReasonCode = "quota_exhausted"
	ReasonSafetyMarginInsufficient ReasonCode = "safety_margin_insufficient"
	ReasonRateStateUnknown         ReasonCode = "rate_state_unknown"
	ReasonRateLimited              ReasonCode = "rate_limited"
	ReasonCircuitOpen              ReasonCode = "circuit_open"
	ReasonCircuitStateUnknown      ReasonCode = "circuit_state_unknown"
	ReasonHalfOpenProbeUnavailable ReasonCode = "half_open_probe_unavailable"
	ReasonRetryExcluded            ReasonCode = "retry_candidate_excluded"
)

type Reason struct {
	Code     ReasonCode `json:"code"`
	Message  string     `json:"message"`
	Required string     `json:"required,omitempty"`
	Actual   string     `json:"actual,omitempty"`
}

type ScoreBreakdown struct {
	Version           string    `json:"version"`
	Quality           int64     `json:"quality"`
	Capacity          int64     `json:"capacity"`
	Health            int64     `json:"health"`
	Latency           int64     `json:"latency"`
	Context           int64     `json:"context"`
	Stability         int64     `json:"stability"`
	Total             int64     `json:"total"`
	CapacityDimension Dimension `json:"capacity_dimension,omitempty"`
}

func (s ScoreBreakdown) HundredPointScore() float64 { return float64(s.Total) / 100 }

type CandidateEvaluation struct {
	Candidate  Candidate      `json:"candidate"`
	Eligible   bool           `json:"eligible"`
	Rejections []Reason       `json:"rejections,omitempty"`
	Score      ScoreBreakdown `json:"score"`
}

type RankedCandidate struct {
	Candidate Candidate      `json:"candidate"`
	Score     ScoreBreakdown `json:"score"`
}

type Decision struct {
	Selected     *Candidate               `json:"selected,omitempty"`
	Ranked       []RankedCandidate        `json:"ranked,omitempty"`
	Evaluations  []CandidateEvaluation    `json:"evaluations"`
	Attempt      int                      `json:"attempt"`
	StreamLocked bool                     `json:"stream_locked"`
	Error        *canonical.PassportError `json:"error,omitempty"`
}

type ScoreInput struct {
	Candidate         Candidate
	CapacityPercent   int
	CapacityDimension Dimension
	RequiredContext   int64
}

type Scorer interface {
	Score(ScoreInput) ScoreBreakdown
}
