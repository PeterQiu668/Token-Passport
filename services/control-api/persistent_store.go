package main

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

const runtimeNamespace = "release0"
const runtimeReceiptCacheLimit = 2000

func init() {
	gob.Register(map[string]any{})
}

type PersistentStoreConfig struct {
	Memory      MemoryStoreConfig
	DatabaseURL string
	RedisAddr   string
	RedisPass   string
	RedisPrefix string
	SeedDemo    bool
}

type PersistentStore struct {
	*MemoryStore
	pool    *pgxpool.Pool
	redis   *redis.Client
	quota   *redisQuota
	writeMu sync.Mutex
	quotaMu sync.Mutex

	quotaVersions map[string]int64
	quotaUpdates  chan quotaUpdate
	quotaDone     chan struct{}
	durableWrites chan durableWrite
	durableDone   chan struct{}
	closeOnce     sync.Once
	checkpointMu  sync.RWMutex
	checkpointErr error
	receiptOrder  []string
}

type quotaUpdate struct {
	quota   QuotaSnapshot
	version int64
}

type durableWrite struct {
	kind        string
	reservation Reservation
	receipt     Receipt
	ack         chan error
}

type durableCore struct {
	Bootstrap      DemoBootstrap
	RelayKeys      map[string]RelayKeyRecord
	RelayByDigest  map[string]string
	Connections    map[string]Connection
	Providers      map[string]string
	SecurityEvents []SecurityEvent
}

func NewPersistentStore(ctx context.Context, cfg PersistentStoreConfig) (*PersistentStore, error) {
	if cfg.DatabaseURL == "" || cfg.RedisAddr == "" {
		return nil, errors.New("PASSPORT_DATABASE_URL and PASSPORT_REDIS_ADDR are required")
	}
	memory, err := NewMemoryStore(cfg.Memory)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, fmt.Errorf("open PostgreSQL: %w", err)
	}
	if err := waitForDependency(ctx, "PostgreSQL", pool.Ping); err != nil {
		pool.Close()
		return nil, err
	}
	rdb := redis.NewClient(&redis.Options{Addr: cfg.RedisAddr, Password: cfg.RedisPass})
	if err := waitForDependency(ctx, "Redis", func(pingCtx context.Context) error { return rdb.Ping(pingCtx).Err() }); err != nil {
		pool.Close()
		_ = rdb.Close()
		return nil, err
	}
	store := &PersistentStore{MemoryStore: memory, pool: pool, redis: rdb, quotaVersions: make(map[string]int64)}
	store.quota = newRedisQuota(rdb, cfg.RedisPrefix)
	if err := store.ensureSchema(ctx); err != nil {
		store.Close()
		return nil, err
	}
	if err := store.ensureIdentitySchema(ctx); err != nil {
		store.Close()
		return nil, err
	}
	loaded, err := store.load(ctx)
	if err != nil {
		store.Close()
		return nil, err
	}
	if cfg.SeedDemo {
		if err := store.ensureDemoData(ctx, loaded); err != nil {
			store.Close()
			return nil, err
		}
	}
	if err := store.ensureIdentityBootstrap(ctx); err != nil {
		store.Close()
		return nil, err
	}
	if err := store.loadIdentity(ctx); err != nil {
		store.Close()
		return nil, err
	}
	if err := store.initializeRedis(ctx); err != nil {
		store.Close()
		return nil, err
	}
	store.quotaUpdates = make(chan quotaUpdate, 4096)
	store.quotaDone = make(chan struct{})
	store.durableWrites = make(chan durableWrite, 8192)
	store.durableDone = make(chan struct{})
	go store.runQuotaCheckpoints()
	go store.runDurableWrites()
	return store, nil
}

func waitForDependency(ctx context.Context, name string, ping func(context.Context) error) error {
	waitCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var lastErr error
	for {
		if err := ping(waitCtx); err == nil {
			return nil
		} else {
			lastErr = err
		}
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-waitCtx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return fmt.Errorf("wait for %s: %w", name, lastErr)
		case <-timer.C:
		}
	}
}

func (s *PersistentStore) ensureDemoData(ctx context.Context, loaded bool) error {
	owner := OwnerRef{TenantID: s.bootstrap.Tenant.ID, UserID: s.bootstrap.Users[RoleOwner].ID}
	s.mu.RLock()
	var connection Connection
	for _, candidate := range s.connections {
		if candidate.ProviderID == "mock-free" && candidate.Status == "active" && sameOwner(candidate.TenantID, candidate.UserID, owner) {
			connection = candidate
			break
		}
	}
	_, quotaExists := s.quotas[quotaKey(connection.ID, "tokens")]
	s.mu.RUnlock()
	if connection.ID == "" {
		var err error
		connection, err = s.MemoryStore.SeedDemo(ctx)
		if err != nil {
			return err
		}
		return s.persistAll(ctx)
	}
	if !quotaExists {
		remaining := int64(1000000)
		quota, err := s.MemoryStore.PutQuota(ctx, owner, QuotaSnapshot{
			ConnectionID: connection.ID, QuotaType: "always_free", Dimension: "tokens",
			Remaining: &remaining, LimitValue: &remaining, Confidence: "measured", SourceURL: "mock://release0",
		})
		if err != nil {
			return err
		}
		if err := s.saveQuota(ctx, quota); err != nil {
			return err
		}
	}
	if !loaded {
		return s.saveCore(ctx)
	}
	return nil
}

func (s *PersistentStore) Close() {
	s.closeOnce.Do(func() {
		if s.durableWrites != nil {
			close(s.durableWrites)
			<-s.durableDone
		}
		if s.quotaUpdates != nil {
			close(s.quotaUpdates)
			<-s.quotaDone
		}
	})
	if s.redis != nil {
		_ = s.redis.Close()
	}
	if s.pool != nil {
		s.pool.Close()
	}
}

func (s *PersistentStore) StoreKind() string { return "postgres+redis" }

func (s *PersistentStore) Health(ctx context.Context) map[string]any {
	pgErr := s.pool.Ping(ctx)
	redisErr := s.redis.Ping(ctx).Err()
	s.checkpointMu.RLock()
	checkpointErr := s.checkpointErr
	s.checkpointMu.RUnlock()
	return map[string]any{
		"status":           healthLabel(pgErr == nil && redisErr == nil && checkpointErr == nil),
		"store":            s.StoreKind(),
		"postgresql":       healthLabel(pgErr == nil),
		"redis":            healthLabel(redisErr == nil),
		"quota_checkpoint": healthLabel(checkpointErr == nil),
	}
}

func healthLabel(ok bool) string {
	if ok {
		return "ok"
	}
	return "unavailable"
}

func (s *PersistentStore) ensureSchema(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
CREATE TABLE IF NOT EXISTS tp_runtime_core (
  namespace text PRIMARY KEY,
  payload bytea NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS tp_runtime_receipts (
  request_id text PRIMARY KEY,
  tenant_id text NOT NULL,
  user_id text NOT NULL,
  payload bytea NOT NULL,
  created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS tp_runtime_receipts_owner_created_idx
  ON tp_runtime_receipts (tenant_id, user_id, created_at DESC);
CREATE TABLE IF NOT EXISTS tp_runtime_quotas (
  quota_key text PRIMARY KEY,
  connection_id text NOT NULL,
  dimension text NOT NULL,
  payload bytea NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  version bigint NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS tp_runtime_reservations (
  reservation_id text PRIMARY KEY,
  request_id text NOT NULL,
  connection_id text NOT NULL,
  payload bytea NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  state text,
  expires_at timestamptz,
  UNIQUE (request_id, connection_id)
);
ALTER TABLE tp_runtime_quotas ADD COLUMN IF NOT EXISTS version bigint NOT NULL DEFAULT 0;
ALTER TABLE tp_runtime_reservations ADD COLUMN IF NOT EXISTS state text;
ALTER TABLE tp_runtime_reservations ADD COLUMN IF NOT EXISTS expires_at timestamptz;`)
	if err != nil {
		return fmt.Errorf("ensure runtime schema: %w", err)
	}
	return nil
}

func encodeGob(value any) ([]byte, error) {
	var buffer bytes.Buffer
	if err := gob.NewEncoder(&buffer).Encode(value); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func decodeGob(payload []byte, value any) error {
	return gob.NewDecoder(bytes.NewReader(payload)).Decode(value)
}

func (s *PersistentStore) captureCore() durableCore {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return durableCore{
		Bootstrap:      s.bootstrap,
		RelayKeys:      cloneDurableMap(s.relayKeys),
		RelayByDigest:  cloneDurableMap(s.relayByDigest),
		Connections:    cloneDurableMap(s.connections),
		Providers:      cloneDurableMap(s.providers),
		SecurityEvents: append([]SecurityEvent(nil), s.securityEvents...),
	}
}

func cloneDurableMap[K comparable, V any](source map[K]V) map[K]V {
	result := make(map[K]V, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func (s *PersistentStore) restoreCore(core durableCore) {
	// Gob leaves newly added fields at their zero values. Normalize legacy
	// snapshots before they are used to seed rows constrained by newer schemas.
	defaults := s.captureCore()
	if core.Bootstrap.Tenant.ID == "" {
		core.Bootstrap.Tenant = defaults.Bootstrap.Tenant
	} else {
		if core.Bootstrap.Tenant.Status == "" {
			core.Bootstrap.Tenant.Status = "active"
		}
		if core.Bootstrap.Tenant.Version < 1 {
			core.Bootstrap.Tenant.Version = 1
		}
		if core.Bootstrap.Tenant.UpdatedAt.IsZero() {
			core.Bootstrap.Tenant.UpdatedAt = core.Bootstrap.Tenant.CreatedAt
		}
	}
	normalizedUsers := make(map[Role]User, len(defaults.Bootstrap.Users))
	for role, fallback := range defaults.Bootstrap.Users {
		user, ok := core.Bootstrap.Users[role]
		if !ok || user.ID == "" {
			normalizedUsers[role] = fallback
			continue
		}
		if user.Status == "" {
			user.Status = "active"
		}
		if user.Version < 1 {
			user.Version = 1
		}
		if user.UpdatedAt.IsZero() {
			user.UpdatedAt = user.CreatedAt
		}
		normalizedUsers[role] = user
	}
	core.Bootstrap.Users = normalizedUsers
	if core.RelayKeys == nil {
		core.RelayKeys = make(map[string]RelayKeyRecord)
	}
	if core.RelayByDigest == nil {
		core.RelayByDigest = make(map[string]string)
	}
	if core.Connections == nil {
		core.Connections = make(map[string]Connection)
	}
	if core.Providers == nil {
		core.Providers = make(map[string]string)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.bootstrap = core.Bootstrap
	s.relayKeys = core.RelayKeys
	s.relayByDigest = core.RelayByDigest
	s.connections = core.Connections
	s.providers = core.Providers
	s.securityEvents = core.SecurityEvents
}

func (s *PersistentStore) RecordAuditEvent(ctx context.Context, actor Actor, eventType, resourceID string) error {
	if err := s.MemoryStore.RecordAuditEvent(ctx, actor, eventType, resourceID); err != nil {
		return err
	}
	return s.saveCore(ctx)
}
func (s *PersistentStore) saveCore(ctx context.Context) error {
	payload, err := encodeGob(s.captureCore())
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO tp_runtime_core(namespace,payload,updated_at)
VALUES($1,$2,now()) ON CONFLICT(namespace) DO UPDATE SET payload=excluded.payload,updated_at=now()`, runtimeNamespace, payload)
	return err
}

func (s *PersistentStore) saveQuota(ctx context.Context, quota QuotaSnapshot, suppliedVersion ...int64) error {
	payload, err := encodeGob(quota)
	if err != nil {
		return err
	}
	version := int64(0)
	if len(suppliedVersion) > 0 {
		version = suppliedVersion[0]
	} else {
		s.mu.RLock()
		version = s.quotaVersions[quotaKey(quota.ConnectionID, quota.Dimension)]
		s.mu.RUnlock()
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO tp_runtime_quotas(quota_key,connection_id,dimension,payload,updated_at,version)
VALUES($1,$2,$3,$4,now(),$5) ON CONFLICT(quota_key) DO UPDATE
SET payload=excluded.payload,updated_at=now(),version=excluded.version
WHERE tp_runtime_quotas.version <= excluded.version`,
		persistentQuotaKey(quota.ConnectionID, quota.Dimension), quota.ConnectionID, quota.Dimension, payload, version)
	return err
}

func persistentQuotaKey(connectionID, dimension string) string {
	return connectionID + ":" + dimension
}

func (s *PersistentStore) queueQuotaCheckpoint(quota QuotaSnapshot, version int64) {
	s.quotaUpdates <- quotaUpdate{quota: quota, version: version}
}

func (s *PersistentStore) runQuotaCheckpoints() {
	defer close(s.quotaDone)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	pending := make(map[string]quotaUpdate)
	flush := func() {
		for key, update := range pending {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := s.saveQuota(ctx, update.quota, update.version)
			cancel()
			s.checkpointMu.Lock()
			s.checkpointErr = err
			s.checkpointMu.Unlock()
			if err == nil {
				delete(pending, key)
			}
		}
	}
	for {
		select {
		case update, ok := <-s.quotaUpdates:
			if !ok {
				flush()
				return
			}
			key := quotaKey(update.quota.ConnectionID, update.quota.Dimension)
			if current, exists := pending[key]; !exists || update.version >= current.version {
				pending[key] = update
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (s *PersistentStore) runDurableWrites() {
	defer close(s.durableDone)
	const maxBatch = 256
	for {
		first, ok := <-s.durableWrites
		if !ok {
			return
		}
		items := []durableWrite{first}
		timer := time.NewTimer(5 * time.Millisecond)
	collect:
		for len(items) < maxBatch {
			select {
			case item, open := <-s.durableWrites:
				if !open {
					break collect
				}
				items = append(items, item)
			case <-timer.C:
				break collect
			}
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		s.flushDurableWrites(items)
	}
}

func (s *PersistentStore) flushDurableWrites(items []durableWrite) {
	batch := &pgx.Batch{}
	valid := make([]durableWrite, 0, len(items))
	for _, item := range items {
		switch item.kind {
		case "reservation":
			payload, err := encodeGob(item.reservation)
			if err != nil {
				item.ack <- err
				continue
			}
			batch.Queue(`INSERT INTO tp_runtime_reservations(reservation_id,request_id,connection_id,payload,updated_at,state,expires_at)
VALUES($1,$2,$3,$4,now(),$5,$6) ON CONFLICT(reservation_id) DO UPDATE
SET payload=excluded.payload,updated_at=now(),state=excluded.state,expires_at=excluded.expires_at`,
				item.reservation.ID, item.reservation.RequestID, item.reservation.ConnectionID, payload,
				item.reservation.State, item.reservation.ExpiresAt)
		case "receipt":
			payload, err := encodeGob(item.receipt)
			if err != nil {
				item.ack <- err
				continue
			}
			batch.Queue(`INSERT INTO tp_runtime_receipts(request_id,tenant_id,user_id,payload,created_at)
VALUES($1,$2,$3,$4,$5) ON CONFLICT(request_id) DO NOTHING`,
				item.receipt.RequestID, item.receipt.TenantID, item.receipt.UserID, payload, item.receipt.CreatedAt)
		default:
			item.ack <- fmt.Errorf("unsupported durable write kind %q", item.kind)
			continue
		}
		valid = append(valid, item)
	}
	if len(valid) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	results := s.pool.SendBatch(ctx, batch)
	for _, item := range valid {
		_, err := results.Exec()
		item.ack <- err
	}
	_ = results.Close()
	cancel()
}

func (s *PersistentStore) saveReservationDirect(ctx context.Context, reservation Reservation) error {
	payload, err := encodeGob(reservation)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO tp_runtime_reservations(reservation_id,request_id,connection_id,payload,updated_at,state,expires_at)
VALUES($1,$2,$3,$4,now(),$5,$6) ON CONFLICT(reservation_id) DO UPDATE
SET payload=excluded.payload,updated_at=now(),state=excluded.state,expires_at=excluded.expires_at`,
		reservation.ID, reservation.RequestID, reservation.ConnectionID, payload, reservation.State, reservation.ExpiresAt)
	return err
}

func (s *PersistentStore) saveReceiptDirect(ctx context.Context, receipt Receipt) error {
	payload, err := encodeGob(receipt)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO tp_runtime_receipts(request_id,tenant_id,user_id,payload,created_at)
VALUES($1,$2,$3,$4,$5) ON CONFLICT(request_id) DO NOTHING`,
		receipt.RequestID, receipt.TenantID, receipt.UserID, payload, receipt.CreatedAt)
	return err
}

func (s *PersistentStore) saveReservation(ctx context.Context, reservation Reservation) error {
	if s.durableWrites == nil {
		return s.saveReservationDirect(ctx, reservation)
	}
	ack := make(chan error, 1)
	select {
	case s.durableWrites <- durableWrite{kind: "reservation", reservation: reservation, ack: ack}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-ack:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *PersistentStore) saveReceipt(ctx context.Context, receipt Receipt) error {
	if s.durableWrites == nil {
		return s.saveReceiptDirect(ctx, receipt)
	}
	ack := make(chan error, 1)
	select {
	case s.durableWrites <- durableWrite{kind: "receipt", receipt: receipt, ack: ack}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-ack:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *PersistentStore) persistAll(ctx context.Context) error {
	if err := s.saveCore(ctx); err != nil {
		return err
	}
	s.mu.RLock()
	quotas := cloneDurableMap(s.quotas)
	reservations := cloneDurableMap(s.reservations)
	receipts := cloneDurableMap(s.receipts)
	s.mu.RUnlock()
	for _, quota := range quotas {
		if err := s.saveQuota(ctx, quota); err != nil {
			return err
		}
	}
	for _, reservation := range reservations {
		if err := s.saveReservationDirect(ctx, reservation); err != nil {
			return err
		}
	}
	for _, receipt := range receipts {
		if err := s.saveReceiptDirect(ctx, receipt); err != nil {
			return err
		}
	}
	return nil
}

func (s *PersistentStore) load(ctx context.Context) (bool, error) {
	var payload []byte
	err := s.pool.QueryRow(ctx, `SELECT payload FROM tp_runtime_core WHERE namespace=$1`, runtimeNamespace).Scan(&payload)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return false, err
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	var core durableCore
	if err := decodeGob(payload, &core); err != nil {
		return false, fmt.Errorf("decode runtime core: %w", err)
	}
	s.restoreCore(core)
	if err := s.loadRows(ctx, `SELECT payload FROM tp_runtime_quotas`, func(payload []byte) error {
		var item QuotaSnapshot
		if err := decodeGob(payload, &item); err != nil {
			return err
		}
		s.quotas[quotaKey(item.ConnectionID, item.Dimension)] = item
		return nil
	}); err != nil {
		return false, err
	}
	if err := s.loadRows(ctx, `SELECT payload FROM tp_runtime_reservations WHERE state IN ('reserved','dispatched')`, func(payload []byte) error {
		var item Reservation
		if err := decodeGob(payload, &item); err != nil {
			return err
		}
		s.reservations[item.ID] = item
		s.reservationIndex[item.RequestID+"\x00"+item.ConnectionID] = item.ID
		return nil
	}); err != nil {
		return false, err
	}
	if err := s.loadRows(ctx, `SELECT payload FROM (
SELECT payload,created_at FROM tp_runtime_receipts ORDER BY created_at DESC LIMIT 2000
) recent ORDER BY created_at ASC`, func(payload []byte) error {
		var item Receipt
		if err := decodeGob(payload, &item); err != nil {
			return err
		}
		s.receipts[item.RequestID] = item
		s.receiptOrder = append(s.receiptOrder, item.RequestID)
		return nil
	}); err != nil {
		return false, err
	}
	return true, nil
}

func (s *PersistentStore) loadRows(ctx context.Context, query string, apply func([]byte) error) error {
	rows, err := s.pool.Query(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			return err
		}
		if err := apply(payload); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *PersistentStore) initializeRedis(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, quota := range s.quotas {
		state, err := s.quota.read(ctx, quota.ConnectionID, quota.Dimension)
		if errors.Is(err, errNotFound) {
			quota.Reserved = 0
			if err := s.quota.setQuota(ctx, quota); err != nil {
				return err
			}
			for _, reservation := range s.reservations {
				if reservation.ConnectionID != quota.ConnectionID || reservation.Dimension != quota.Dimension ||
					(reservation.State != "reserved" && reservation.State != "dispatched") {
					continue
				}
				_, state, reserveErr := s.quota.reserve(ctx, OwnerRef{TenantID: reservation.TenantID, UserID: reservation.UserID}, reservation)
				if reserveErr != nil && !errors.Is(reserveErr, errQuota) {
					return reserveErr
				}
				if reserveErr == nil && reservation.State == "dispatched" {
					if _, _, transitionErr := s.quota.transition(ctx, OwnerRef{TenantID: reservation.TenantID, UserID: reservation.UserID}, reservation, "dispatched", 0); transitionErr != nil {
						return transitionErr
					}
				}
				quota.Reserved = state.Reserved
			}
			s.quotas[key] = quota
			continue
		}
		if err != nil {
			return err
		}
		remaining := state.Remaining
		quota.Remaining = &remaining
		quota.Reserved = state.Reserved
		s.quotas[key] = quota
		s.quotaVersions[key] = state.Version
	}
	return nil
}

func (s *PersistentStore) CreateRelayKey(ctx context.Context, actor Actor, name string) (RelayKeyRecord, string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	record, secret, err := s.MemoryStore.CreateRelayKey(ctx, actor, name)
	if err != nil {
		return record, secret, err
	}
	if err := s.saveCore(ctx); err != nil {
		return RelayKeyRecord{}, "", err
	}
	return record, secret, nil
}

func (s *PersistentStore) RevokeRelayKey(ctx context.Context, actor Actor, id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.MemoryStore.RevokeRelayKey(ctx, actor, id); err != nil {
		return err
	}
	return s.saveCore(ctx)
}

func (s *PersistentStore) CreateConnection(ctx context.Context, actor Actor, providerID, name, credential, scope string, pooling bool) (Connection, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	item, err := s.MemoryStore.CreateConnection(ctx, actor, providerID, name, credential, scope, pooling)
	if err != nil {
		return item, err
	}
	if err := s.saveCore(ctx); err != nil {
		return Connection{}, err
	}
	return item, nil
}

func (s *PersistentStore) VerifyConnection(ctx context.Context, actor Actor, id string) (Connection, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	item, err := s.MemoryStore.VerifyConnection(ctx, actor, id)
	if err != nil {
		return item, err
	}
	if err := s.saveCore(ctx); err != nil {
		return Connection{}, err
	}
	return item, nil
}

func (s *PersistentStore) RevokeConnection(ctx context.Context, actor Actor, id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.MemoryStore.RevokeConnection(ctx, actor, id); err != nil {
		return err
	}
	return s.saveCore(ctx)
}

func (s *PersistentStore) PutQuota(ctx context.Context, owner OwnerRef, snapshot QuotaSnapshot) (QuotaSnapshot, error) {
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	item, err := s.MemoryStore.PutQuota(ctx, owner, snapshot)
	if err != nil {
		return item, err
	}
	if err := s.quota.setQuota(ctx, item); err != nil {
		return QuotaSnapshot{}, err
	}
	state, err := s.quota.read(ctx, item.ConnectionID, item.Dimension)
	if err != nil {
		return QuotaSnapshot{}, err
	}
	remaining := state.Remaining
	item.Remaining = &remaining
	item.Reserved = state.Reserved
	s.applyQuotaState(item.ConnectionID, item.Dimension, state)
	if err := s.saveQuota(ctx, item, state.Version); err != nil {
		return QuotaSnapshot{}, err
	}
	return item, nil
}

func (s *PersistentStore) Reserve(ctx context.Context, owner OwnerRef, requestID, connectionID, dimension string, amount int64, ttl time.Duration) (Reservation, error) {
	if requestID == "" || amount <= 0 || ttl <= 0 || ttl > 2*time.Minute || !validDimension(dimension) {
		return Reservation{}, errInvalid
	}
	s.mu.RLock()
	connection, ok := s.connections[connectionID]
	s.mu.RUnlock()
	if !ok || !sameOwner(connection.TenantID, connection.UserID, owner) || connection.Status != "active" {
		return Reservation{}, errNotFound
	}
	id, err := randomID("rsv_")
	if err != nil {
		return Reservation{}, err
	}
	now := s.now().UTC()
	item := Reservation{ID: id, RequestID: requestID, TenantID: owner.TenantID, UserID: owner.UserID,
		ConnectionID: connectionID, Dimension: dimension, Amount: amount, State: "reserved",
		ExpiresAt: now.Add(ttl), CreatedAt: now}
	actualID, state, err := s.quota.reserve(ctx, owner, item)
	if err != nil {
		return Reservation{}, err
	}
	if actualID != item.ID {
		s.mu.RLock()
		existing, exists := s.reservations[actualID]
		s.mu.RUnlock()
		if exists {
			return existing, nil
		}
		existing, loadErr := s.loadReservation(ctx, actualID)
		if loadErr == nil {
			return existing, nil
		}
		if errors.Is(loadErr, pgx.ErrNoRows) {
			return Reservation{}, errConflict
		}
		return Reservation{}, loadErr
	}
	quota := s.applyQuotaState(connectionID, dimension, state)
	s.mu.Lock()
	s.reservations[item.ID] = item
	s.reservationIndex[requestID+"\x00"+connectionID] = item.ID
	s.mu.Unlock()
	if err := s.saveReservation(ctx, item); err != nil {
		return Reservation{}, err
	}
	s.queueQuotaCheckpoint(quota, state.Version)
	return item, nil
}

func (s *PersistentStore) loadReservation(ctx context.Context, id string) (Reservation, error) {
	var payload []byte
	if err := s.pool.QueryRow(ctx, `SELECT payload FROM tp_runtime_reservations WHERE reservation_id=$1`, id).Scan(&payload); err != nil {
		return Reservation{}, err
	}
	var item Reservation
	if err := decodeGob(payload, &item); err != nil {
		return Reservation{}, err
	}
	return item, nil
}

func (s *PersistentStore) TransitionReservation(ctx context.Context, owner OwnerRef, id, target string, actualAmount int64) (Reservation, error) {
	if target != "dispatched" && target != "settled" && target != "released" && target != "expired" {
		return Reservation{}, errInvalid
	}
	s.mu.RLock()
	item, ok := s.reservations[id]
	s.mu.RUnlock()
	if !ok || !sameOwner(item.TenantID, item.UserID, owner) {
		return Reservation{}, errNotFound
	}
	state, resultingState, err := s.quota.transition(ctx, owner, item, target, actualAmount)
	if err != nil {
		return Reservation{}, err
	}
	quota := s.applyQuotaState(item.ConnectionID, item.Dimension, state)
	s.mu.Lock()
	item.State = resultingState
	if resultingState == "settled" && item.SettledAt == nil {
		now := s.now().UTC()
		item.SettledAt = &now
	}
	s.reservations[id] = item
	s.mu.Unlock()
	if err := s.saveReservation(ctx, item); err != nil {
		return Reservation{}, err
	}
	s.queueQuotaCheckpoint(quota, state.Version)
	if resultingState == "settled" || resultingState == "released" || resultingState == "expired" {
		s.mu.Lock()
		delete(s.reservations, id)
		delete(s.reservationIndex, item.RequestID+"\x00"+item.ConnectionID)
		s.mu.Unlock()
	}
	return item, nil
}

func (s *PersistentStore) GetQuota(ctx context.Context, owner OwnerRef, connectionID, dimension string) (QuotaSnapshot, error) {
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	s.mu.RLock()
	connection, ok := s.connections[connectionID]
	quota, quotaOK := s.quotas[quotaKey(connectionID, dimension)]
	s.mu.RUnlock()
	if !ok || !sameOwner(connection.TenantID, connection.UserID, owner) || !quotaOK {
		return QuotaSnapshot{}, errNotFound
	}
	state, err := s.quota.read(ctx, connectionID, dimension)
	if err != nil {
		return QuotaSnapshot{}, err
	}
	quota = s.applyQuotaState(connectionID, dimension, state)
	if err := s.saveQuota(ctx, quota, state.Version); err != nil {
		return QuotaSnapshot{}, err
	}
	return cloneQuota(quota), nil
}

func (s *PersistentStore) applyQuotaState(connectionID, dimension string, state redisQuotaState) QuotaSnapshot {
	key := quotaKey(connectionID, dimension)
	s.mu.Lock()
	defer s.mu.Unlock()
	quota := s.quotas[key]
	if state.Version >= s.quotaVersions[key] {
		remaining := state.Remaining
		quota.Remaining = &remaining
		quota.Reserved = state.Reserved
		s.quotas[key] = quota
		s.quotaVersions[key] = state.Version
	}
	return quota
}

func (s *PersistentStore) PutReceipt(ctx context.Context, receipt Receipt) error {
	s.mu.RLock()
	_, wasCached := s.receipts[receipt.RequestID]
	s.mu.RUnlock()
	if err := s.MemoryStore.PutReceipt(ctx, receipt); err != nil {
		return err
	}
	s.mu.RLock()
	stored := s.receipts[receipt.RequestID]
	s.mu.RUnlock()
	if err := s.saveReceipt(ctx, stored); err != nil {
		return err
	}
	s.mu.Lock()
	if !wasCached {
		s.receiptOrder = append(s.receiptOrder, stored.RequestID)
	}
	if len(s.receiptOrder) > runtimeReceiptCacheLimit {
		evicted := s.receiptOrder[0]
		s.receiptOrder = s.receiptOrder[1:]
		delete(s.receipts, evicted)
	}
	s.mu.Unlock()
	return nil
}

func (s *PersistentStore) GetReceipt(ctx context.Context, actor Actor, requestID string) (Receipt, error) {
	item, err := s.MemoryStore.GetReceipt(ctx, actor, requestID)
	if err == nil || !errors.Is(err, errNotFound) {
		return item, err
	}
	if !canReadOwnReceipts(actor.Role) {
		return Receipt{}, errForbidden
	}
	var payload []byte
	scanErr := s.pool.QueryRow(ctx, `SELECT payload FROM tp_runtime_receipts
WHERE request_id=$1 AND tenant_id=$2 AND user_id=$3`, requestID, actor.TenantID, actor.UserID).Scan(&payload)
	if errors.Is(scanErr, pgx.ErrNoRows) {
		return Receipt{}, errNotFound
	}
	if scanErr != nil {
		return Receipt{}, scanErr
	}
	if err := decodeGob(payload, &item); err != nil {
		return Receipt{}, err
	}
	return item, nil
}
