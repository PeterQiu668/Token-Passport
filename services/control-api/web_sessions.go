package main

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
)

type distributedWebSessionStore interface {
	CreateDistributedWebSession(context.Context, DistributedWebSessionInput) (DistributedWebSessionCreated, error)
	ResolveDistributedWebSession(context.Context, string, string) (DistributedWebSessionResolved, error)
	RevokeDistributedWebSession(context.Context, string) error
}

type DistributedWebSessionInput struct {
	TenantID     string
	UserID       string
	ControlToken string
	CSRFToken    string
	TTL          time.Duration
}

type DistributedWebSessionCreated struct {
	SessionToken string    `json:"session_token"`
	Identity     Actor     `json:"identity"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type DistributedWebSessionResolved struct {
	Identity     Actor     `json:"identity"`
	ControlToken string    `json:"control_token"`
	CSRFDigest   string    `json:"csrf_digest"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type distributedWebSessionPayload struct {
	TenantID               string    `json:"tenant_id"`
	UserID                 string    `json:"user_id"`
	Role                   Role      `json:"role"`
	SessionVersion         int64     `json:"session_version"`
	CSRFDigest             string    `json:"csrf_digest"`
	ControlTokenCiphertext string    `json:"control_token_ciphertext"`
	ControlTokenNonce      string    `json:"control_token_nonce"`
	CreatedAt              time.Time `json:"created_at"`
	LastSeenAt             time.Time `json:"last_seen_at"`
	ExpiresAt              time.Time `json:"expires_at"`
}

var createWebSessionScript = redis.NewScript(`
local currentVersion = redis.call('GET', KEYS[3])
if currentVersion and tonumber(currentVersion) ~= tonumber(ARGV[4]) then
  return 'VERSION_MISMATCH'
end
redis.call('SET', KEYS[1], ARGV[1], 'EX', ARGV[2])
redis.call('SADD', KEYS[2], ARGV[3])
local currentTTL = redis.call('TTL', KEYS[2])
if currentTTL < tonumber(ARGV[2]) then
  redis.call('EXPIRE', KEYS[2], ARGV[2])
end
if not currentVersion then
  redis.call('SET', KEYS[3], ARGV[4])
end
return 'OK'
`)

func (s *PersistentStore) CreateDistributedWebSession(ctx context.Context, input DistributedWebSessionInput) (DistributedWebSessionCreated, error) {
	input.TenantID = strings.TrimSpace(input.TenantID)
	input.UserID = strings.TrimSpace(input.UserID)
	if input.TenantID == "" || input.UserID == "" || input.ControlToken == "" || len(input.ControlToken) > 16384 ||
		len(input.CSRFToken) < 32 || len(input.CSRFToken) > 512 || input.TTL < 5*time.Minute || input.TTL > 24*time.Hour {
		return DistributedWebSessionCreated{}, errInvalid
	}
	membership, err := s.activeMembershipFromDB(ctx, input.TenantID, input.UserID)
	if err != nil {
		return DistributedWebSessionCreated{}, err
	}
	token, err := randomToken("tpws_", 32)
	if err != nil {
		return DistributedWebSessionCreated{}, err
	}
	digest := digestKey(domainDigest(s.pepper, "web-session", token))
	csrfDigest := digestKey(domainDigest(s.pepper, "web-csrf", input.CSRFToken))
	aad := webSessionAAD(input.TenantID, input.UserID, membership.SessionVersion)
	ciphertext, nonce, err := s.box.encrypt([]byte(input.ControlToken), aad)
	if err != nil {
		return DistributedWebSessionCreated{}, err
	}
	now := s.now().UTC()
	payload := distributedWebSessionPayload{
		TenantID: input.TenantID, UserID: input.UserID, Role: membership.Role, SessionVersion: membership.SessionVersion,
		CSRFDigest: csrfDigest, ControlTokenCiphertext: base64.RawStdEncoding.EncodeToString(ciphertext),
		ControlTokenNonce: base64.RawStdEncoding.EncodeToString(nonce), CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(input.TTL),
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return DistributedWebSessionCreated{}, err
	}
	sessionKey := s.webSessionKey(digest)
	userKey := s.userSessionsKey(input.TenantID, input.UserID)
	versionKey := s.sessionVersionKey(input.TenantID, input.UserID)
	status, err := createWebSessionScript.Run(ctx, s.redis, []string{sessionKey, userKey, versionKey},
		encoded, int64(input.TTL/time.Second), digest, membership.SessionVersion).Text()
	if err != nil {
		return DistributedWebSessionCreated{}, err
	}
	if status != "OK" {
		return DistributedWebSessionCreated{}, errUnauthenticated
	}
	return DistributedWebSessionCreated{
		SessionToken: token,
		Identity:     Actor{TenantID: input.TenantID, UserID: input.UserID, Role: membership.Role, AuthKind: "distributed_session"},
		ExpiresAt:    payload.ExpiresAt,
	}, nil
}

func (s *PersistentStore) ResolveDistributedWebSession(ctx context.Context, sessionToken, csrfToken string) (DistributedWebSessionResolved, error) {
	digest, err := s.webSessionDigest(sessionToken)
	if err != nil {
		return DistributedWebSessionResolved{}, err
	}
	csrfDigest, err := s.webSessionCSRFDigest(csrfToken)
	if err != nil {
		return DistributedWebSessionResolved{}, err
	}
	return s.resolveDistributedWebSessionDigest(ctx, digest, csrfDigest)
}

func (s *PersistentStore) resolveDistributedWebSessionDigest(ctx context.Context, digest, csrfDigest string) (DistributedWebSessionResolved, error) {
	if !validSessionDigest(digest) {
		return DistributedWebSessionResolved{}, errInvalid
	}
	sessionKey := s.webSessionKey(digest)
	encoded, err := s.redis.Get(ctx, sessionKey).Bytes()
	if errors.Is(err, redis.Nil) {
		return DistributedWebSessionResolved{}, errNotFound
	}
	if err != nil {
		return DistributedWebSessionResolved{}, err
	}
	var payload distributedWebSessionPayload
	if err := json.Unmarshal(encoded, &payload); err != nil {
		_ = s.redis.Del(ctx, sessionKey).Err()
		return DistributedWebSessionResolved{}, errUnauthenticated
	}
	if subtle.ConstantTimeCompare([]byte(payload.CSRFDigest), []byte(csrfDigest)) != 1 {
		return DistributedWebSessionResolved{}, errUnauthenticated
	}
	now := s.now().UTC()
	if !now.Before(payload.ExpiresAt) {
		_ = s.revokeDistributedWebSessionDigest(ctx, digest)
		return DistributedWebSessionResolved{}, errExpired
	}
	membership, err := s.activeMembershipFromDB(ctx, payload.TenantID, payload.UserID)
	if err != nil || membership.SessionVersion != payload.SessionVersion {
		_ = s.revokeDistributedWebSessionDigest(ctx, digest)
		return DistributedWebSessionResolved{}, errUnauthenticated
	}
	version, err := s.redis.Get(ctx, s.sessionVersionKey(payload.TenantID, payload.UserID)).Int64()
	if err != nil || version != payload.SessionVersion {
		_ = s.revokeDistributedWebSessionDigest(ctx, digest)
		return DistributedWebSessionResolved{}, errUnauthenticated
	}
	ciphertext, err := base64.RawStdEncoding.DecodeString(payload.ControlTokenCiphertext)
	if err != nil {
		return DistributedWebSessionResolved{}, errUnauthenticated
	}
	nonce, err := base64.RawStdEncoding.DecodeString(payload.ControlTokenNonce)
	if err != nil {
		return DistributedWebSessionResolved{}, errUnauthenticated
	}
	controlToken, err := s.box.decrypt(ciphertext, nonce, webSessionAAD(payload.TenantID, payload.UserID, payload.SessionVersion))
	if err != nil {
		return DistributedWebSessionResolved{}, errUnauthenticated
	}
	payload.LastSeenAt = now
	remaining := payload.ExpiresAt.Sub(now)
	if remaining > 0 {
		if refreshed, marshalErr := json.Marshal(payload); marshalErr == nil {
			_ = s.redis.Set(ctx, sessionKey, refreshed, remaining).Err()
		}
	}
	return DistributedWebSessionResolved{
		Identity:     Actor{TenantID: payload.TenantID, UserID: payload.UserID, Role: membership.Role, AuthKind: "distributed_session"},
		ControlToken: string(controlToken), CSRFDigest: payload.CSRFDigest, ExpiresAt: payload.ExpiresAt,
	}, nil
}

func (s *PersistentStore) RevokeDistributedWebSession(ctx context.Context, sessionToken string) error {
	digest, err := s.webSessionDigest(sessionToken)
	if err != nil {
		return err
	}
	return s.revokeDistributedWebSessionDigest(ctx, digest)
}

func (s *PersistentStore) revokeDistributedWebSessionDigest(ctx context.Context, digest string) error {
	if !validSessionDigest(digest) {
		return errInvalid
	}
	sessionKey := s.webSessionKey(digest)
	encoded, err := s.redis.Get(ctx, sessionKey).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil
	}
	if err != nil {
		return err
	}
	var payload distributedWebSessionPayload
	if err := json.Unmarshal(encoded, &payload); err != nil {
		return s.redis.Del(ctx, sessionKey).Err()
	}
	pipe := s.redis.TxPipeline()
	pipe.Del(ctx, sessionKey)
	pipe.SRem(ctx, s.userSessionsKey(payload.TenantID, payload.UserID), digest)
	_, err = pipe.Exec(ctx)
	return err
}

func (s *PersistentStore) invalidateDistributedSessions(ctx context.Context, tenantID, userID string) error {
	membership, err := s.membershipIncludingInactive(ctx, tenantID, userID)
	if err != nil {
		return err
	}
	userKey := s.userSessionsKey(tenantID, userID)
	digests, err := s.redis.SMembers(ctx, userKey).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return err
	}
	pipe := s.redis.TxPipeline()
	for _, digest := range digests {
		if validSessionDigest(digest) {
			pipe.Del(ctx, s.webSessionKey(digest))
		}
	}
	pipe.Del(ctx, userKey)
	pipe.Set(ctx, s.sessionVersionKey(tenantID, userID), membership.SessionVersion, 0)
	_, err = pipe.Exec(ctx)
	return err
}

func (s *PersistentStore) membershipIncludingInactive(ctx context.Context, tenantID, userID string) (Membership, error) {
	var item Membership
	err := s.pool.QueryRow(ctx, `SELECT tenant_id::text,user_id::text,role,status,mfa_required,version,session_version,created_at,updated_at,disabled_at,removed_at
FROM memberships WHERE tenant_id=$1 AND user_id=$2`, tenantID, userID).
		Scan(&item.TenantID, &item.UserID, &item.Role, &item.Status, &item.MFARequired, &item.Version,
			&item.SessionVersion, &item.CreatedAt, &item.UpdatedAt, &item.DisabledAt, &item.RemovedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Membership{}, errNotFound
	}
	return item, err
}

func (s *PersistentStore) webSessionKey(digest string) string {
	return s.quota.prefix + ":session:v1:" + digest
}
func (s *PersistentStore) webSessionDigest(sessionToken string) (string, error) {
	if !validWebSessionToken(sessionToken) {
		return "", errInvalid
	}
	return digestKey(domainDigest(s.pepper, "web-session", sessionToken)), nil
}

func (s *PersistentStore) webSessionCSRFDigest(csrfToken string) (string, error) {
	if len(csrfToken) < 32 || len(csrfToken) > 512 {
		return "", errInvalid
	}
	return digestKey(domainDigest(s.pepper, "web-csrf", csrfToken)), nil
}

func (s *PersistentStore) userSessionsKey(tenantID, userID string) string {
	return s.quota.prefix + ":user-sessions:v1:" + tenantID + ":" + userID
}

func (s *PersistentStore) sessionVersionKey(tenantID, userID string) string {
	return s.quota.prefix + ":session-version:v1:" + tenantID + ":" + userID
}

func webSessionAAD(tenantID, userID string, version int64) []byte {
	return []byte(fmt.Sprintf("web-session|tenant=%s|user=%s|version=%d", tenantID, userID, version))
}

func validSessionDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validWebSessionToken(value string) bool {
	const prefix = "tpws_"
	if !strings.HasPrefix(value, prefix) || len(value) < len(prefix)+32 || len(value) > 128 {
		return false
	}
	for _, char := range value[len(prefix):] {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '-' || char == '_' {
			continue
		}
		return false
	}
	return true
}
func parseSessionTTL(seconds int) time.Duration {
	if seconds == 0 {
		return 12 * time.Hour
	}
	return time.Duration(seconds) * time.Second
}
