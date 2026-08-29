package main

import (
	"context"
	"crypto/hmac"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	errNotFound        = errors.New("resource not found")
	errForbidden       = errors.New("authorization denied")
	errUnauthenticated = errors.New("authentication failed")
	errInvalid         = errors.New("invalid request")
	errConflict        = errors.New("resource conflict")
	errQuota           = errors.New("free capacity unavailable")
	errExpired         = errors.New("resource expired")
)

type OwnerRef struct {
	TenantID string `json:"tenant_id"`
	UserID   string `json:"user_id"`
}

type Store interface {
	Bootstrap() DemoBootstrap
	IssueDemoSession(ctx context.Context, role Role) (string, Actor, error)
	IssueBrowserSession(ctx context.Context, actor Actor) (string, Actor, error)
	Authenticate(ctx context.Context, bearer string) (Actor, error)
	CreateRelayKey(ctx context.Context, actor Actor, name string) (RelayKeyRecord, string, error)
	ListRelayKeys(ctx context.Context, actor Actor) ([]RelayKeyRecord, error)
	RevokeRelayKey(ctx context.Context, actor Actor, id string) error
	CreateConnection(ctx context.Context, actor Actor, providerID, name, credential, scope string, pooling bool) (Connection, error)
	ListConnections(ctx context.Context, actor Actor) ([]Connection, error)
	VerifyConnection(ctx context.Context, actor Actor, id string) (Connection, error)
	RevokeConnection(ctx context.Context, actor Actor, id string) error
	PutQuota(ctx context.Context, owner OwnerRef, snapshot QuotaSnapshot) (QuotaSnapshot, error)
	Reserve(ctx context.Context, owner OwnerRef, requestID, connectionID, dimension string, amount int64, ttl time.Duration) (Reservation, error)
	TransitionReservation(ctx context.Context, owner OwnerRef, id, target string, actualAmount int64) (Reservation, error)
	GetQuota(ctx context.Context, owner OwnerRef, connectionID, dimension string) (QuotaSnapshot, error)
	PutReceipt(ctx context.Context, receipt Receipt) error
	GetReceipt(ctx context.Context, actor Actor, requestID string) (Receipt, error)
	ListReceipts(ctx context.Context, actor Actor) ([]Receipt, error)
	IssueCredentialGrant(ctx context.Context, binding GrantBinding, ttl time.Duration) (string, time.Time, error)
	ConsumeCredentialGrant(ctx context.Context, token string, binding GrantBinding) (string, error)
	ListRouteCandidates(ctx context.Context, owner OwnerRef) ([]RouteCandidate, error)
	ListAdminProviders(ctx context.Context, actor Actor, tenantID string) ([]AdminProvider, error)
	ListAdminConnections(ctx context.Context, actor Actor, tenantID string) ([]AdminConnection, error)
	ListAdminTenants(ctx context.Context, actor Actor, tenantID string) ([]AdminTenant, error)
	ListAdminOperations(ctx context.Context, actor Actor, tenantID string) ([]AdminOperation, error)
	RecordAuditEvent(ctx context.Context, actor Actor, eventType, resourceID string) error
	ListAdminSecurityEvents(ctx context.Context, actor Actor, tenantID string) ([]SecurityEvent, error)
	ListAdminReceipts(ctx context.Context, actor Actor, tenantID string) ([]Receipt, error)
}

type MemoryStoreConfig struct {
	MasterKey       []byte
	Pepper          []byte
	KeyVersion      int
	Now             func() time.Time
	MockProviderURL string
}

type MemoryStore struct {
	mu sync.RWMutex

	box       *secretBox
	pepper    []byte
	now       func() time.Time
	bootstrap DemoBootstrap

	sessions         map[string]Actor
	relayKeys        map[string]RelayKeyRecord
	relayByDigest    map[string]string
	connections      map[string]Connection
	providers        map[string]string
	quotas           map[string]QuotaSnapshot
	reservations     map[string]Reservation
	reservationIndex map[string]string
	receipts         map[string]Receipt
	securityEvents   []SecurityEvent
	grants           map[string]credentialGrant
	mockProviderURL  string
}

func NewMemoryStore(cfg MemoryStoreConfig) (*MemoryStore, error) {
	if len(cfg.Pepper) < 32 {
		return nil, errors.New("pepper must be at least 32 bytes")
	}
	box, err := newSecretBox(cfg.MasterKey, cfg.KeyVersion)
	if err != nil {
		return nil, err
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	created := now().UTC()
	tenant := Tenant{ID: "00000000-0000-4000-8000-000000000001", Name: "Token Passport Demo", Mode: "private_team", CreatedAt: created}
	users := make(map[Role]User, len(validRoles))
	roles := []Role{RoleOwner, RoleAdmin, RoleMember, RolePlatformOps}
	for i, role := range roles {
		users[role] = User{
			ID:          "00000000-0000-4000-8000-00000000000" + string(rune('2'+i)),
			Email:       string(role) + "@demo.token-passport.local",
			DisplayName: "Demo " + string(role),
			CreatedAt:   created,
		}
	}
	return &MemoryStore{
		box:              box,
		pepper:           append([]byte(nil), cfg.Pepper...),
		now:              now,
		bootstrap:        DemoBootstrap{Tenant: tenant, Users: users},
		sessions:         make(map[string]Actor),
		relayKeys:        make(map[string]RelayKeyRecord),
		relayByDigest:    make(map[string]string),
		connections:      make(map[string]Connection),
		providers:        map[string]string{"mock-free": "active", "mock-paused": "paused"},
		quotas:           make(map[string]QuotaSnapshot),
		reservations:     make(map[string]Reservation),
		reservationIndex: make(map[string]string),
		receipts:         make(map[string]Receipt),
		grants:           make(map[string]credentialGrant),
		mockProviderURL:  strings.TrimRight(cfg.MockProviderURL, "/"),
	}, nil
}

func (s *MemoryStore) SeedDemo(ctx context.Context) (Connection, error) {
	actor := Actor{TenantID: s.bootstrap.Tenant.ID, UserID: s.bootstrap.Users[RoleOwner].ID, Role: RoleOwner, AuthKind: "session"}
	connection, err := s.CreateConnection(ctx, actor, "mock-free", "Release 0 Mock Provider", "mock_provider_release0_only", "member_owned", false)
	if err != nil {
		return Connection{}, err
	}
	connection, err = s.VerifyConnection(ctx, actor, connection.ID)
	if err != nil {
		return Connection{}, err
	}
	remaining := int64(1000000)
	_, err = s.PutQuota(ctx, OwnerRef{TenantID: actor.TenantID, UserID: actor.UserID}, QuotaSnapshot{
		ConnectionID: connection.ID, QuotaType: "always_free", Dimension: "tokens",
		Remaining: &remaining, LimitValue: &remaining, Reserved: 0, Confidence: "measured",
		SourceURL: "mock://release0", ObservedAt: s.now().UTC(),
	})
	return connection, err
}

func (s *MemoryStore) ListRouteCandidates(_ context.Context, owner OwnerRef) ([]RouteCandidate, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.roleForUserLocked(owner.TenantID, owner.UserID) == "" {
		return nil, errForbidden
	}
	items := make([]RouteCandidate, 0)
	for _, connection := range s.connections {
		if connection.TenantID != owner.TenantID || connection.UserID != owner.UserID || connection.Status != "active" {
			continue
		}
		quota, ok := s.quotas[quotaKey(connection.ID, "tokens")]
		if !ok || quota.Remaining == nil {
			continue
		}
		items = append(items, RouteCandidate{
			ID: connection.ID, ProviderID: connection.ProviderID, ConnectionID: connection.ID,
			Model: "mock-free-chat", TargetURL: s.mockProviderURL + "/v1/chat/completions",
			TenantID: connection.TenantID, OwnerUserID: connection.UserID, Ownership: "user",
			CredentialKind: "api_key", PersonalOnly: true, Pooled: false, PoolingAllowed: false,
			Verified: true, Enabled: true,
			Capabilities:    map[string]string{"text": "supported", "tools": "supported", "streaming": "supported", "image_input": "unsupported", "audio_input": "unsupported", "json_schema": "emulated"},
			TrainingDataUse: "no", Region: "local", CostMode: "guaranteed_free", EstimatedCostMicrounits: 0,
			Quota: &RouteQuota{Dimension: quota.Dimension, Remaining: *quota.Remaining, Reserved: quota.Reserved, Confidence: quota.Confidence, ValidUntil: quota.ValidUntil},
			Rate:  map[string]any{"known": true, "available": true}, Breaker: map[string]any{"state": "closed"},
			QualityPercent: 80, HealthPercent: 100, LatencyMS: 15, ContextWindow: 32768, StabilityPercent: 95,
		})
	}
	return items, nil
}

func (s *MemoryStore) Bootstrap() DemoBootstrap {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneBootstrap(s.bootstrap)
}

func (s *MemoryStore) IssueDemoSession(ctx context.Context, role Role) (string, Actor, error) {
	if !validRoles[role] {
		return "", Actor{}, errInvalid
	}
	user := s.bootstrap.Users[role]
	actor := Actor{TenantID: s.bootstrap.Tenant.ID, UserID: user.ID, Role: role}
	return s.IssueBrowserSession(ctx, actor)
}

func (s *MemoryStore) IssueBrowserSession(_ context.Context, actor Actor) (string, Actor, error) {
	actor.TenantID = strings.TrimSpace(actor.TenantID)
	actor.UserID = strings.TrimSpace(actor.UserID)
	if actor.TenantID == "" || actor.UserID == "" || len(actor.TenantID) > 128 || len(actor.UserID) > 128 || !validRoles[actor.Role] {
		return "", Actor{}, errInvalid
	}
	actor.AuthKind = "session"
	token, err := randomToken("tps_", 32)
	if err != nil {
		return "", Actor{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[digestKey(domainDigest(s.pepper, "session", token))] = actor
	return token, actor, nil
}

func (s *MemoryStore) Authenticate(_ context.Context, bearer string) (Actor, error) {
	if bearer == "" {
		return Actor{}, errUnauthenticated
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if strings.HasPrefix(bearer, "tps_") {
		actor, ok := s.sessions[digestKey(domainDigest(s.pepper, "session", bearer))]
		if !ok {
			return Actor{}, errUnauthenticated
		}
		return actor, nil
	}
	if strings.HasPrefix(bearer, "tp_live_") {
		id, ok := s.relayByDigest[digestKey(domainDigest(s.pepper, "relay", bearer))]
		if !ok {
			return Actor{}, errUnauthenticated
		}
		record, ok := s.relayKeys[id]
		if !ok || record.RevokedAt != nil {
			return Actor{}, errUnauthenticated
		}
		role := s.roleForUserLocked(record.TenantID, record.UserID)
		return Actor{TenantID: record.TenantID, UserID: record.UserID, Role: role, AuthKind: "relay_key"}, nil
	}
	return Actor{}, errUnauthenticated
}

func (s *MemoryStore) CreateRelayKey(_ context.Context, actor Actor, name string) (RelayKeyRecord, string, error) {
	if !canManageOwnResources(actor.Role) || strings.TrimSpace(name) == "" || len(name) > 128 {
		return RelayKeyRecord{}, "", errForbiddenOrInvalid(canManageOwnResources(actor.Role))
	}
	plaintext, err := randomToken("tp_live_", 32)
	if err != nil {
		return RelayKeyRecord{}, "", err
	}
	id, err := randomID("key_")
	if err != nil {
		return RelayKeyRecord{}, "", err
	}
	digest := domainDigest(s.pepper, "relay", plaintext)
	prefixLength := 14
	if len(plaintext) < prefixLength {
		prefixLength = len(plaintext)
	}
	record := RelayKeyRecord{
		ID: id, TenantID: actor.TenantID, UserID: actor.UserID, Name: strings.TrimSpace(name),
		Digest: append([]byte(nil), digest...), Prefix: plaintext[:prefixLength], Fingerprint: fingerprint(plaintext),
		LastFour: plaintext[len(plaintext)-4:], MaxCostMicrounits: 0, CreatedAt: s.now().UTC(),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := digestKey(digest)
	if _, exists := s.relayByDigest[key]; exists {
		return RelayKeyRecord{}, "", errConflict
	}
	s.relayKeys[id] = record
	s.relayByDigest[key] = id
	s.recordSecurityEventLocked(actor, "relay_key.created", "info", "relay_key", id)
	return cloneRelayKey(record), plaintext, nil
}

func (s *MemoryStore) ListRelayKeys(_ context.Context, actor Actor) ([]RelayKeyRecord, error) {
	if !canManageOwnResources(actor.Role) {
		return nil, errForbidden
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]RelayKeyRecord, 0)
	for _, record := range s.relayKeys {
		if record.TenantID == actor.TenantID && record.UserID == actor.UserID {
			items = append(items, cloneRelayKey(record))
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	return items, nil
}

func (s *MemoryStore) RevokeRelayKey(_ context.Context, actor Actor, id string) error {
	if !canManageOwnResources(actor.Role) {
		return errForbidden
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.relayKeys[id]
	if !ok || record.TenantID != actor.TenantID || record.UserID != actor.UserID {
		return errNotFound
	}
	if record.RevokedAt == nil {
		now := s.now().UTC()
		record.RevokedAt = &now
		s.relayKeys[id] = record
		s.recordSecurityEventLocked(actor, "relay_key.revoked", "warning", "relay_key", id)
	}
	return nil
}

func (s *MemoryStore) CreateConnection(_ context.Context, actor Actor, providerID, name, credential, scope string, pooling bool) (Connection, error) {
	if !canManageOwnResources(actor.Role) {
		return Connection{}, errForbidden
	}
	if strings.TrimSpace(name) == "" || credential == "" || len(credential) > 8192 || pooling {
		return Connection{}, errInvalid
	}
	if scope != "personal_only" && scope != "member_owned" && scope != "organization_api" {
		return Connection{}, errInvalid
	}
	if scope == "organization_api" && actor.Role != RoleOwner && actor.Role != RoleAdmin {
		return Connection{}, errForbidden
	}
	s.mu.RLock()
	lifecycle, ok := s.providers[providerID]
	s.mu.RUnlock()
	if !ok || lifecycle != "active" {
		return Connection{}, errInvalid
	}
	id, err := randomID("conn_")
	if err != nil {
		return Connection{}, err
	}
	aad := credentialAAD(actor.TenantID, actor.UserID, id, s.box.version)
	ciphertext, nonce, err := s.box.encrypt([]byte(credential), aad)
	if err != nil {
		return Connection{}, err
	}
	record := Connection{
		ID: id, TenantID: actor.TenantID, UserID: actor.UserID, ProviderID: providerID,
		Name: strings.TrimSpace(name), CredentialCiphertext: ciphertext, CredentialNonce: nonce,
		CredentialKeyVersion: s.box.version, CredentialFingerprint: fingerprint(credential),
		AuthorizationScope: scope, PoolingAllowed: false, Status: "pending", CreatedAt: s.now().UTC(),
	}
	s.mu.Lock()
	s.connections[id] = record
	s.recordSecurityEventLocked(actor, "connection.created", "info", "connection", id)
	s.mu.Unlock()
	return cloneConnection(record), nil
}

func (s *MemoryStore) ListConnections(_ context.Context, actor Actor) ([]Connection, error) {
	if !canManageOwnResources(actor.Role) {
		return nil, errForbidden
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Connection, 0)
	for _, record := range s.connections {
		if record.TenantID == actor.TenantID && record.UserID == actor.UserID {
			items = append(items, cloneConnection(record))
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	return items, nil
}

func (s *MemoryStore) VerifyConnection(_ context.Context, actor Actor, id string) (Connection, error) {
	if !canManageOwnResources(actor.Role) {
		return Connection{}, errForbidden
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.connections[id]
	if !ok || record.TenantID != actor.TenantID || record.UserID != actor.UserID {
		return Connection{}, errNotFound
	}
	if record.Status == "revoked" {
		return Connection{}, errConflict
	}
	if _, err := s.decryptConnectionLocked(record); err != nil {
		return Connection{}, err
	}
	now := s.now().UTC()
	record.Status = "active"
	record.VerifiedAt = &now
	s.connections[id] = record
	s.recordSecurityEventLocked(actor, "connection.verified", "info", "connection", id)
	return cloneConnection(record), nil
}

func (s *MemoryStore) RevokeConnection(_ context.Context, actor Actor, id string) error {
	if !canManageOwnResources(actor.Role) {
		return errForbidden
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.connections[id]
	if !ok || record.TenantID != actor.TenantID || record.UserID != actor.UserID {
		return errNotFound
	}
	if record.RevokedAt == nil {
		now := s.now().UTC()
		record.RevokedAt = &now
		record.Status = "revoked"
		zero(record.CredentialCiphertext)
		zero(record.CredentialNonce)
		record.CredentialCiphertext = nil
		record.CredentialNonce = nil
		s.connections[id] = record
		s.recordSecurityEventLocked(actor, "connection.revoked", "warning", "connection", id)
		for key, grant := range s.grants {
			if grant.Binding.ConnectionID == id {
				delete(s.grants, key)
			}
		}
	}
	return nil
}

func (s *MemoryStore) PutQuota(_ context.Context, owner OwnerRef, snapshot QuotaSnapshot) (QuotaSnapshot, error) {
	if snapshot.Dimension == "" || snapshot.Remaining == nil || *snapshot.Remaining < 0 || snapshot.Reserved < 0 {
		return QuotaSnapshot{}, errInvalid
	}
	if !validQuotaType(snapshot.QuotaType) || !validDimension(snapshot.Dimension) || !validConfidence(snapshot.Confidence) {
		return QuotaSnapshot{}, errInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	connection, ok := s.connections[snapshot.ConnectionID]
	if !ok || !sameOwner(connection.TenantID, connection.UserID, owner) || connection.Status != "active" {
		return QuotaSnapshot{}, errNotFound
	}
	if snapshot.ID == "" {
		id, err := randomID("quota_")
		if err != nil {
			return QuotaSnapshot{}, err
		}
		snapshot.ID = id
	}
	snapshot.ObservedAt = s.now().UTC()
	snapshot.Reserved = 0
	s.quotas[quotaKey(snapshot.ConnectionID, snapshot.Dimension)] = cloneQuota(snapshot)
	return cloneQuota(snapshot), nil
}

func (s *MemoryStore) Reserve(_ context.Context, owner OwnerRef, requestID, connectionID, dimension string, amount int64, ttl time.Duration) (Reservation, error) {
	if requestID == "" || amount <= 0 || ttl <= 0 || ttl > 2*time.Minute || !validDimension(dimension) {
		return Reservation{}, errInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireReservationsLocked()
	connection, ok := s.connections[connectionID]
	if !ok || !sameOwner(connection.TenantID, connection.UserID, owner) || connection.Status != "active" {
		return Reservation{}, errNotFound
	}
	indexKey := requestID + "\x00" + connectionID
	if existingID, ok := s.reservationIndex[indexKey]; ok {
		existing := s.reservations[existingID]
		if existing.Amount != amount || existing.Dimension != dimension {
			return Reservation{}, errConflict
		}
		return existing, nil
	}
	qk := quotaKey(connectionID, dimension)
	quota, ok := s.quotas[qk]
	if !ok || quota.Remaining == nil || *quota.Remaining-quota.Reserved < amount {
		return Reservation{}, errQuota
	}
	id, err := randomID("rsv_")
	if err != nil {
		return Reservation{}, err
	}
	now := s.now().UTC()
	reservation := Reservation{
		ID: id, RequestID: requestID, TenantID: owner.TenantID, UserID: owner.UserID,
		ConnectionID: connectionID, Dimension: dimension, Amount: amount, State: "reserved",
		ExpiresAt: now.Add(ttl), CreatedAt: now,
	}
	quota.Reserved += amount
	s.quotas[qk] = quota
	s.reservations[id] = reservation
	s.reservationIndex[indexKey] = id
	return reservation, nil
}

func (s *MemoryStore) TransitionReservation(_ context.Context, owner OwnerRef, id, target string, actualAmount int64) (Reservation, error) {
	if target != "dispatched" && target != "settled" && target != "released" && target != "expired" {
		return Reservation{}, errInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireReservationsLocked()
	reservation, ok := s.reservations[id]
	if !ok || !sameOwner(reservation.TenantID, reservation.UserID, owner) {
		return Reservation{}, errNotFound
	}
	if reservation.State == target {
		return reservation, nil
	}
	if !validReservationTransition(reservation.State, target) {
		return Reservation{}, errConflict
	}
	quota, ok := s.quotas[quotaKey(reservation.ConnectionID, reservation.Dimension)]
	if !ok || quota.Remaining == nil || quota.Reserved < reservation.Amount {
		return Reservation{}, errConflict
	}
	if target == "settled" {
		if actualAmount < 0 || actualAmount > reservation.Amount || *quota.Remaining < actualAmount {
			return Reservation{}, errInvalid
		}
		remaining := *quota.Remaining - actualAmount
		quota.Remaining = &remaining
		quota.Reserved -= reservation.Amount
		now := s.now().UTC()
		reservation.SettledAt = &now
	} else if target == "released" || target == "expired" {
		quota.Reserved -= reservation.Amount
	}
	reservation.State = target
	s.quotas[quotaKey(reservation.ConnectionID, reservation.Dimension)] = quota
	s.reservations[id] = reservation
	return reservation, nil
}

func (s *MemoryStore) GetQuota(_ context.Context, owner OwnerRef, connectionID, dimension string) (QuotaSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireReservationsLocked()
	connection, ok := s.connections[connectionID]
	if !ok || !sameOwner(connection.TenantID, connection.UserID, owner) {
		return QuotaSnapshot{}, errNotFound
	}
	quota, ok := s.quotas[quotaKey(connectionID, dimension)]
	if !ok {
		return QuotaSnapshot{}, errNotFound
	}
	return cloneQuota(quota), nil
}

func (s *MemoryStore) PutReceipt(_ context.Context, receipt Receipt) error {
	if receipt.RequestID == "" || receipt.TenantID == "" || receipt.UserID == "" || receipt.ModelAlias == "" ||
		!validReceiptStatus(receipt.Status) || receipt.CostMicrounits != 0 {
		return errInvalid
	}
	if receipt.CreatedAt.IsZero() {
		receipt.CreatedAt = s.now().UTC()
	}
	if receipt.Attempts == nil {
		receipt.Attempts = []map[string]any{}
	}
	if receipt.Usage == nil {
		receipt.Usage = map[string]any{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.receipts[receipt.RequestID]; ok {
		if existing.TenantID == receipt.TenantID && existing.UserID == receipt.UserID {
			return nil
		}
		return errConflict
	}
	s.receipts[receipt.RequestID] = cloneReceipt(receipt)
	return nil
}

func (s *MemoryStore) GetReceipt(_ context.Context, actor Actor, requestID string) (Receipt, error) {
	if !canReadOwnReceipts(actor.Role) {
		return Receipt{}, errForbidden
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	receipt, ok := s.receipts[requestID]
	if !ok || receipt.TenantID != actor.TenantID || receipt.UserID != actor.UserID {
		return Receipt{}, errNotFound
	}
	return cloneReceipt(receipt), nil
}

func (s *MemoryStore) ListReceipts(_ context.Context, actor Actor) ([]Receipt, error) {
	if !canReadOwnReceipts(actor.Role) {
		return nil, errForbidden
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Receipt, 0)
	for _, receipt := range s.receipts {
		if receipt.TenantID == actor.TenantID && receipt.UserID == actor.UserID {
			items = append(items, cloneReceipt(receipt))
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	return items, nil
}

func (s *MemoryStore) IssueCredentialGrant(_ context.Context, binding GrantBinding, ttl time.Duration) (string, time.Time, error) {
	if !validBinding(binding) || ttl <= 0 || ttl > 30*time.Second {
		return "", time.Time{}, errInvalid
	}
	token, err := randomToken("tpg_", 32)
	if err != nil {
		return "", time.Time{}, err
	}
	digest := domainDigest(s.pepper, "grant", token)
	s.mu.Lock()
	defer s.mu.Unlock()
	connection, ok := s.connections[binding.ConnectionID]
	if !ok || connection.Status != "active" || connection.ProviderID != binding.ProviderID ||
		!sameOwner(connection.TenantID, connection.UserID, OwnerRef{binding.TenantID, binding.UserID}) {
		return "", time.Time{}, errNotFound
	}
	expires := s.now().UTC().Add(ttl)
	s.grants[digestKey(digest)] = credentialGrant{Digest: append([]byte(nil), digest...), Binding: binding, ExpiresAt: expires}
	return token, expires, nil
}

func (s *MemoryStore) ConsumeCredentialGrant(_ context.Context, token string, binding GrantBinding) (string, error) {
	if !strings.HasPrefix(token, "tpg_") || !validBinding(binding) {
		return "", errInvalid
	}
	key := digestKey(domainDigest(s.pepper, "grant", token))
	s.mu.Lock()
	defer s.mu.Unlock()
	grant, ok := s.grants[key]
	if !ok {
		return "", errNotFound
	}
	// GETDEL semantics: every presented valid grant is burned before any check or decrypt.
	delete(s.grants, key)
	if !hmac.Equal(grant.Digest, domainDigest(s.pepper, "grant", token)) {
		return "", errUnauthenticated
	}
	if !s.now().UTC().Before(grant.ExpiresAt) {
		return "", errExpired
	}
	if grant.Binding != binding {
		return "", errForbidden
	}
	connection, ok := s.connections[binding.ConnectionID]
	if !ok || connection.Status != "active" || connection.ProviderID != binding.ProviderID ||
		!sameOwner(connection.TenantID, connection.UserID, OwnerRef{binding.TenantID, binding.UserID}) {
		return "", errNotFound
	}
	plaintext, err := s.decryptConnectionLocked(connection)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

func (s *MemoryStore) decryptConnectionLocked(connection Connection) ([]byte, error) {
	aad := credentialAAD(connection.TenantID, connection.UserID, connection.ID, connection.CredentialKeyVersion)
	return s.box.decrypt(connection.CredentialCiphertext, connection.CredentialNonce, aad)
}

func (s *MemoryStore) expireReservationsLocked() {
	now := s.now().UTC()
	for id, reservation := range s.reservations {
		if (reservation.State == "reserved" || reservation.State == "dispatched") && !now.Before(reservation.ExpiresAt) {
			qk := quotaKey(reservation.ConnectionID, reservation.Dimension)
			quota, ok := s.quotas[qk]
			if ok && quota.Reserved >= reservation.Amount {
				quota.Reserved -= reservation.Amount
				s.quotas[qk] = quota
			}
			reservation.State = "expired"
			s.reservations[id] = reservation
		}
	}
}

func (s *MemoryStore) roleForUserLocked(tenantID, userID string) Role {
	if tenantID != s.bootstrap.Tenant.ID {
		return RoleMember
	}
	for role, user := range s.bootstrap.Users {
		if user.ID == userID {
			return role
		}
	}
	return RoleMember
}

func canManageOwnResources(role Role) bool {
	return role == RoleOwner || role == RoleAdmin || role == RoleMember
}

func canReadOwnReceipts(role Role) bool {
	return canManageOwnResources(role)
}

func errForbiddenOrInvalid(authorized bool) error {
	if authorized {
		return errInvalid
	}
	return errForbidden
}

func sameOwner(tenantID, userID string, owner OwnerRef) bool {
	return tenantID == owner.TenantID && userID == owner.UserID
}

func quotaKey(connectionID, dimension string) string {
	return connectionID + "\x00" + dimension
}

func validQuotaType(v string) bool {
	return v == "one_time" || v == "daily_refill" || v == "rate_only" || v == "always_free" || v == "promo"
}

func validDimension(v string) bool {
	switch v {
	case "tokens", "requests", "characters", "neurons", "seconds", "images", "minutes", "concurrent":
		return true
	default:
		return false
	}
}

func validConfidence(v string) bool {
	return v == "measured" || v == "documented" || v == "inferred" || v == "unknown"
}

func validReceiptStatus(v string) bool {
	return v == "succeeded" || v == "failed" || v == "blocked" || v == "cancelled"
}

func validReservationTransition(from, to string) bool {
	if from == "reserved" {
		return to == "dispatched" || to == "settled" || to == "released" || to == "expired"
	}
	if from == "dispatched" {
		return to == "settled" || to == "released" || to == "expired"
	}
	return false
}

func validBinding(binding GrantBinding) bool {
	return binding.TenantID != "" && binding.UserID != "" && binding.RequestID != "" &&
		binding.ConnectionID != "" && binding.ProviderID != "" && binding.Model != "" &&
		binding.TargetHost != "" && len(binding.TargetHost) <= 255
}

func cloneBootstrap(in DemoBootstrap) DemoBootstrap {
	users := make(map[Role]User, len(in.Users))
	for role, user := range in.Users {
		users[role] = user
	}
	return DemoBootstrap{Tenant: in.Tenant, Users: users}
}

func cloneRelayKey(in RelayKeyRecord) RelayKeyRecord {
	out := in
	out.Digest = append([]byte(nil), in.Digest...)
	return out
}

func cloneConnection(in Connection) Connection {
	out := in
	out.CredentialCiphertext = append([]byte(nil), in.CredentialCiphertext...)
	out.CredentialNonce = append([]byte(nil), in.CredentialNonce...)
	return out
}

func cloneQuota(in QuotaSnapshot) QuotaSnapshot {
	out := in
	if in.Remaining != nil {
		v := *in.Remaining
		out.Remaining = &v
	}
	if in.LimitValue != nil {
		v := *in.LimitValue
		out.LimitValue = &v
	}
	return out
}

func cloneReceipt(in Receipt) Receipt {
	out := in
	out.Route = cloneMap(in.Route)
	out.Usage = cloneMap(in.Usage)
	out.CounterfactualPaidCost = cloneMap(in.CounterfactualPaidCost)
	out.RateLimit = cloneMap(in.RateLimit)
	out.Cache = cloneMap(in.Cache)
	out.Attempts = make([]map[string]any, len(in.Attempts))
	for i, attempt := range in.Attempts {
		out.Attempts[i] = cloneMap(attempt)
	}
	return out
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
