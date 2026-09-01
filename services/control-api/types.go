package main

import "time"

type Role string

const (
	RoleOwner       Role = "owner"
	RoleAdmin       Role = "admin"
	RoleMember      Role = "member"
	RolePlatformOps Role = "platform_ops"
)

var validRoles = map[Role]bool{
	RoleOwner: true, RoleAdmin: true, RoleMember: true, RolePlatformOps: true,
}

type Actor struct {
	TenantID string `json:"tenant_id"`
	UserID   string `json:"user_id"`
	Role     Role   `json:"role"`
	AuthKind string `json:"auth_kind"`
}

type Tenant struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Mode       string     `json:"mode"`
	Status     string     `json:"status"`
	Version    int64      `json:"version"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	DisabledAt *time.Time `json:"disabled_at,omitempty"`
}

type User struct {
	ID          string     `json:"id"`
	Email       string     `json:"email"`
	DisplayName string     `json:"display_name"`
	Status      string     `json:"status"`
	Version     int64      `json:"version"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	DisabledAt  *time.Time `json:"disabled_at,omitempty"`
}

type Membership struct {
	TenantID       string     `json:"tenant_id"`
	UserID         string     `json:"user_id"`
	Role           Role       `json:"role"`
	Status         string     `json:"status"`
	MFARequired    bool       `json:"mfa_required"`
	Version        int64      `json:"version"`
	SessionVersion int64      `json:"-"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	DisabledAt     *time.Time `json:"disabled_at,omitempty"`
	RemovedAt      *time.Time `json:"removed_at,omitempty"`
}

type Invitation struct {
	ID         string     `json:"id"`
	TenantID   string     `json:"tenant_id"`
	Email      string     `json:"email"`
	Role       Role       `json:"role"`
	Status     string     `json:"status"`
	ExpiresAt  time.Time  `json:"expires_at"`
	CreatedAt  time.Time  `json:"created_at"`
	AcceptedAt *time.Time `json:"accepted_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	Digest     []byte     `json:"-"`
}

type IdentityAuditEvent struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	ActorUserID  string    `json:"actor_user_id"`
	ActorRole    Role      `json:"actor_role"`
	Action       string    `json:"action"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
	Reason       string    `json:"reason"`
	BeforeHash   string    `json:"before_hash"`
	AfterHash    string    `json:"after_hash"`
	PreviousHash string    `json:"previous_hash"`
	EventHash    string    `json:"event_hash"`
	CreatedAt    time.Time `json:"created_at"`
}

type RelayKeyRecord struct {
	ID                string     `json:"id"`
	TenantID          string     `json:"tenant_id"`
	UserID            string     `json:"user_id"`
	Name              string     `json:"name"`
	Digest            []byte     `json:"-"`
	Prefix            string     `json:"prefix"`
	Fingerprint       string     `json:"fingerprint"`
	LastFour          string     `json:"last_four"`
	MaxCostMicrounits int64      `json:"max_cost_microunits"`
	RevokedAt         *time.Time `json:"revoked_at"`
	CreatedAt         time.Time  `json:"created_at"`
}

type Connection struct {
	ID                    string     `json:"id"`
	TenantID              string     `json:"tenant_id"`
	UserID                string     `json:"user_id"`
	ProviderID            string     `json:"provider_id"`
	Name                  string     `json:"name"`
	CredentialCiphertext  []byte     `json:"-"`
	CredentialNonce       []byte     `json:"-"`
	CredentialKeyVersion  int        `json:"credential_key_version"`
	CredentialFingerprint string     `json:"credential_fingerprint"`
	AuthorizationScope    string     `json:"authorization_scope"`
	PoolingAllowed        bool       `json:"pooling_allowed"`
	Status                string     `json:"status"`
	VerifiedAt            *time.Time `json:"verified_at"`
	RevokedAt             *time.Time `json:"revoked_at"`
	CreatedAt             time.Time  `json:"created_at"`
}

type QuotaSnapshot struct {
	ID           string     `json:"id"`
	ConnectionID string     `json:"connection_id"`
	QuotaType    string     `json:"quota_type"`
	Dimension    string     `json:"dimension"`
	Remaining    *int64     `json:"remaining"`
	LimitValue   *int64     `json:"limit_value"`
	Reserved     int64      `json:"reserved"`
	Confidence   string     `json:"confidence"`
	SourceURL    string     `json:"source_url,omitempty"`
	ResetAt      *time.Time `json:"reset_at,omitempty"`
	ValidUntil   *time.Time `json:"valid_until,omitempty"`
	ObservedAt   time.Time  `json:"observed_at"`
}

type Reservation struct {
	ID           string     `json:"id"`
	RequestID    string     `json:"request_id"`
	TenantID     string     `json:"tenant_id"`
	UserID       string     `json:"user_id"`
	ConnectionID string     `json:"connection_id"`
	Dimension    string     `json:"dimension"`
	Amount       int64      `json:"amount"`
	State        string     `json:"state"`
	ExpiresAt    time.Time  `json:"expires_at"`
	CreatedAt    time.Time  `json:"created_at"`
	SettledAt    *time.Time `json:"settled_at,omitempty"`
}

type Receipt struct {
	RequestID              string           `json:"request_id"`
	TenantID               string           `json:"tenant_id"`
	UserID                 string           `json:"user_id"`
	Status                 string           `json:"status"`
	ModelAlias             string           `json:"model_alias"`
	SelectedProvider       string           `json:"selected_provider,omitempty"`
	SelectedModel          string           `json:"selected_model,omitempty"`
	RouteReason            string           `json:"route_reason,omitempty"`
	Route                  map[string]any   `json:"route,omitempty"`
	Usage                  map[string]any   `json:"usage"`
	Attempts               []map[string]any `json:"attempts"`
	CostMicrounits         int64            `json:"cost_microunits"`
	CounterfactualPaidCost map[string]any   `json:"counterfactual_paid_cost,omitempty"`
	RateLimit              map[string]any   `json:"rate_limit,omitempty"`
	Cache                  map[string]any   `json:"cache,omitempty"`
	ErrorCode              string           `json:"error_code,omitempty"`
	CreatedAt              time.Time        `json:"created_at"`
	CompletedAt            *time.Time       `json:"completed_at"`
}

type GrantBinding struct {
	TenantID     string `json:"tenant_id"`
	UserID       string `json:"user_id"`
	RequestID    string `json:"request_id"`
	ConnectionID string `json:"connection_id"`
	ProviderID   string `json:"provider_id"`
	Model        string `json:"model"`
	TargetHost   string `json:"target_host"`
}

type RouteQuota struct {
	Dimension  string     `json:"dimension"`
	Remaining  int64      `json:"remaining"`
	Reserved   int64      `json:"reserved"`
	Confidence string     `json:"confidence"`
	ValidUntil *time.Time `json:"valid_until,omitempty"`
}

type RouteCandidate struct {
	ID                      string            `json:"id"`
	ProviderID              string            `json:"provider_id"`
	ConnectionID            string            `json:"connection_id"`
	Model                   string            `json:"model"`
	TargetURL               string            `json:"target_url"`
	TenantID                string            `json:"tenant_id"`
	OwnerUserID             string            `json:"owner_user_id"`
	Ownership               string            `json:"ownership"`
	CredentialKind          string            `json:"credential_kind"`
	PersonalOnly            bool              `json:"personal_only"`
	Pooled                  bool              `json:"pooled"`
	PoolingAllowed          bool              `json:"pooling_allowed"`
	Verified                bool              `json:"verified"`
	Enabled                 bool              `json:"enabled"`
	Capabilities            map[string]string `json:"capabilities"`
	TrainingDataUse         string            `json:"training_data_use"`
	Region                  string            `json:"region"`
	CostMode                string            `json:"cost_mode"`
	EstimatedCostMicrounits int64             `json:"estimated_cost_microunits"`
	Quota                   *RouteQuota       `json:"quota,omitempty"`
	Rate                    map[string]any    `json:"rate"`
	Breaker                 map[string]any    `json:"breaker"`
	QualityPercent          int               `json:"quality_percent"`
	HealthPercent           int               `json:"health_percent"`
	LatencyMS               int64             `json:"latency_ms"`
	ContextWindow           int64             `json:"context_window"`
	StabilityPercent        int               `json:"stability_percent"`
}

type credentialGrant struct {
	Digest    []byte
	Binding   GrantBinding
	ExpiresAt time.Time
}

type DemoBootstrap struct {
	Tenant Tenant        `json:"tenant"`
	Users  map[Role]User `json:"users"`
}

type APIError struct {
	Code         string         `json:"code"`
	Message      string         `json:"message"`
	RequestID    string         `json:"request_id"`
	Retryable    bool           `json:"retryable"`
	RetryAfterMS int            `json:"retry_after_ms,omitempty"`
	Details      map[string]any `json:"details,omitempty"`
}

type AdminProvider struct {
	ID                string `json:"id"`
	Lifecycle         string `json:"lifecycle"`
	ConnectionCount   int    `json:"connection_count"`
	ActiveConnections int    `json:"active_connections"`
}

type AdminConnection struct {
	ID                 string     `json:"id"`
	TenantID           string     `json:"tenant_id"`
	UserID             string     `json:"user_id"`
	ProviderID         string     `json:"provider_id"`
	Name               string     `json:"name"`
	AuthorizationScope string     `json:"authorization_scope"`
	PoolingAllowed     bool       `json:"pooling_allowed"`
	Status             string     `json:"status"`
	VerifiedAt         *time.Time `json:"verified_at,omitempty"`
	RevokedAt          *time.Time `json:"revoked_at,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
}

type AdminTenant struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Mode            string    `json:"mode"`
	UserCount       int       `json:"user_count"`
	ConnectionCount int       `json:"connection_count"`
	ReceiptCount    int       `json:"receipt_count"`
	CreatedAt       time.Time `json:"created_at"`
}

type AdminOperation struct {
	ID           string     `json:"id"`
	Kind         string     `json:"kind"`
	RequestID    string     `json:"request_id"`
	TenantID     string     `json:"tenant_id"`
	UserID       string     `json:"user_id"`
	ConnectionID string     `json:"connection_id,omitempty"`
	ModelAlias   string     `json:"model_alias,omitempty"`
	Status       string     `json:"status"`
	ErrorCode    string     `json:"error_code,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	CompletedAt  *time.Time `json:"completed_at,omitempty"`
}

type SecurityEvent struct {
	ID           string         `json:"id"`
	TenantID     string         `json:"tenant_id"`
	ActorUserID  string         `json:"actor_user_id"`
	ActorRole    Role           `json:"actor_role"`
	Type         string         `json:"type"`
	Severity     string         `json:"severity"`
	ResourceType string         `json:"resource_type"`
	ResourceID   string         `json:"resource_id"`
	Details      map[string]any `json:"details,omitempty"`
	CreatedAt    time.Time      `json:"created_at"`
}
