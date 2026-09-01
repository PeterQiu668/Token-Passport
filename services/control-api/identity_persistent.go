package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

const identityAdvisoryLock int64 = 607235905109

const identitySchemaSQL = `
ALTER TABLE tenants
  ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active',
  ADD COLUMN IF NOT EXISTS version bigint NOT NULL DEFAULT 1,
  ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now(),
  ADD COLUMN IF NOT EXISTS disabled_at timestamptz;
ALTER TABLE users
  ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active',
  ADD COLUMN IF NOT EXISTS version bigint NOT NULL DEFAULT 1,
  ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now(),
  ADD COLUMN IF NOT EXISTS disabled_at timestamptz;
ALTER TABLE memberships
  ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active',
  ADD COLUMN IF NOT EXISTS mfa_required boolean NOT NULL DEFAULT false,
  ADD COLUMN IF NOT EXISTS version bigint NOT NULL DEFAULT 1,
  ADD COLUMN IF NOT EXISTS session_version bigint NOT NULL DEFAULT 1,
  ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now(),
  ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now(),
  ADD COLUMN IF NOT EXISTS disabled_at timestamptz,
  ADD COLUMN IF NOT EXISTS removed_at timestamptz;
CREATE UNIQUE INDEX IF NOT EXISTS users_normalized_email_uidx ON users (lower(email));
CREATE TABLE IF NOT EXISTS tenant_invitations (
  id uuid PRIMARY KEY,
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  email text NOT NULL,
  role text NOT NULL CHECK (role IN ('owner','admin','member')),
  token_digest bytea NOT NULL UNIQUE CHECK (octet_length(token_digest) = 32),
  status text NOT NULL CHECK (status IN ('pending','accepted','revoked','expired')),
  expires_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL,
  accepted_at timestamptz,
  revoked_at timestamptz,
  accepted_by_user_id uuid REFERENCES users(id)
);
CREATE INDEX IF NOT EXISTS tenant_invitations_tenant_status_idx
  ON tenant_invitations (tenant_id, status, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS tenant_invitations_pending_email_uidx
  ON tenant_invitations (tenant_id, lower(email)) WHERE status = 'pending';
ALTER TABLE audit_log
  ADD COLUMN IF NOT EXISTS identity_event_id uuid,
  ADD COLUMN IF NOT EXISTS actor_role text,
  ADD COLUMN IF NOT EXISTS previous_hash text,
  ADD COLUMN IF NOT EXISTS event_hash text;
CREATE UNIQUE INDEX IF NOT EXISTS audit_log_identity_event_uidx
  ON audit_log (identity_event_id) WHERE identity_event_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS audit_log_event_hash_uidx
  ON audit_log (event_hash) WHERE event_hash IS NOT NULL;
CREATE OR REPLACE FUNCTION tp_reject_audit_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION 'audit_log is append-only';
END;
$$;
DROP TRIGGER IF EXISTS audit_log_append_only_update_delete ON audit_log;
CREATE TRIGGER audit_log_append_only_update_delete
BEFORE UPDATE OR DELETE ON audit_log
FOR EACH ROW EXECUTE FUNCTION tp_reject_audit_mutation();
DROP TRIGGER IF EXISTS audit_log_append_only_truncate ON audit_log;
CREATE TRIGGER audit_log_append_only_truncate
BEFORE TRUNCATE ON audit_log
FOR EACH STATEMENT EXECUTE FUNCTION tp_reject_audit_mutation();
`

type identityQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func (s *PersistentStore) ensureIdentitySchema(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, identitySchemaSQL); err != nil {
		return fmt.Errorf("ensure identity schema: %w", err)
	}
	return nil
}

func (s *PersistentStore) ensureIdentityBootstrap(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tenant := s.bootstrap.Tenant
	if _, err := tx.Exec(ctx, `INSERT INTO tenants(id,name,mode,status,version,created_at,updated_at,disabled_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(id) DO NOTHING`,
		tenant.ID, tenant.Name, tenant.Mode, tenant.Status, tenant.Version, tenant.CreatedAt, tenant.UpdatedAt, tenant.DisabledAt); err != nil {
		return err
	}
	for role, user := range s.bootstrap.Users {
		if _, err := tx.Exec(ctx, `INSERT INTO users(id,email,display_name,status,version,created_at,updated_at,disabled_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(id) DO NOTHING`,
			user.ID, user.Email, user.DisplayName, user.Status, user.Version, user.CreatedAt, user.UpdatedAt, user.DisabledAt); err != nil {
			return err
		}
		membership, ok := s.memberships[membershipKey(tenant.ID, user.ID)]
		if !ok {
			createdAt := user.CreatedAt
			if createdAt.IsZero() {
				createdAt = tenant.CreatedAt
			}
			membership = Membership{TenantID: tenant.ID, UserID: user.ID, Role: role, Status: "active", MFARequired: privilegedMFARole(role), Version: 1, SessionVersion: 1, CreatedAt: createdAt, UpdatedAt: createdAt}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO memberships(tenant_id,user_id,role,status,mfa_required,version,session_version,created_at,updated_at,disabled_at,removed_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT(tenant_id,user_id) DO NOTHING`,
			tenant.ID, user.ID, role, membership.Status, membership.MFARequired, membership.Version, membership.SessionVersion,
			membership.CreatedAt, membership.UpdatedAt, membership.DisabledAt, membership.RemovedAt); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *PersistentStore) loadIdentity(ctx context.Context) error {
	return s.loadIdentityFrom(ctx, s.pool)
}

func (s *PersistentStore) loadIdentityFrom(ctx context.Context, query identityQuerier) error {
	tenants := make(map[string]Tenant)
	users := make(map[string]User)
	usersByEmail := make(map[string]string)
	memberships := make(map[string]Membership)
	invitations := make(map[string]Invitation)
	invitationByDigest := make(map[string]string)
	audits := make(map[string][]IdentityAuditEvent)

	rows, err := query.Query(ctx, `SELECT id::text,name,mode,status,version,created_at,updated_at,disabled_at FROM tenants`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var item Tenant
		if err := rows.Scan(&item.ID, &item.Name, &item.Mode, &item.Status, &item.Version, &item.CreatedAt, &item.UpdatedAt, &item.DisabledAt); err != nil {
			rows.Close()
			return err
		}
		tenants[item.ID] = item
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	rows, err = query.Query(ctx, `SELECT id::text,email,display_name,status,version,created_at,updated_at,disabled_at FROM users`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var item User
		if err := rows.Scan(&item.ID, &item.Email, &item.DisplayName, &item.Status, &item.Version, &item.CreatedAt, &item.UpdatedAt, &item.DisabledAt); err != nil {
			rows.Close()
			return err
		}
		users[item.ID] = item
		usersByEmail[normalizeEmail(item.Email)] = item.ID
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	rows, err = query.Query(ctx, `SELECT tenant_id::text,user_id::text,role,status,mfa_required,version,session_version,created_at,updated_at,disabled_at,removed_at FROM memberships`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var item Membership
		if err := rows.Scan(&item.TenantID, &item.UserID, &item.Role, &item.Status, &item.MFARequired, &item.Version, &item.SessionVersion, &item.CreatedAt, &item.UpdatedAt, &item.DisabledAt, &item.RemovedAt); err != nil {
			rows.Close()
			return err
		}
		memberships[membershipKey(item.TenantID, item.UserID)] = item
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	rows, err = query.Query(ctx, `SELECT id::text,tenant_id::text,email,role,token_digest,status,expires_at,created_at,accepted_at,revoked_at FROM tenant_invitations`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var item Invitation
		if err := rows.Scan(&item.ID, &item.TenantID, &item.Email, &item.Role, &item.Digest, &item.Status, &item.ExpiresAt, &item.CreatedAt, &item.AcceptedAt, &item.RevokedAt); err != nil {
			rows.Close()
			return err
		}
		invitations[item.ID] = item
		if item.Status == "pending" {
			invitationByDigest[digestKey(item.Digest)] = item.ID
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	rows, err = query.Query(ctx, `SELECT identity_event_id::text,tenant_id::text,COALESCE(actor_user_id::text,$1),actor_role,action,resource_type,resource_id,reason,before_hash,after_hash,COALESCE(previous_hash,''),event_hash,created_at
FROM audit_log WHERE identity_event_id IS NOT NULL ORDER BY id`, zeroUserID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var item IdentityAuditEvent
		if err := rows.Scan(&item.ID, &item.TenantID, &item.ActorUserID, &item.ActorRole, &item.Action, &item.ResourceType,
			&item.ResourceID, &item.Reason, &item.BeforeHash, &item.AfterHash, &item.PreviousHash, &item.EventHash, &item.CreatedAt); err != nil {
			rows.Close()
			return err
		}
		audits[item.TenantID] = append(audits[item.TenantID], item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	s.mu.Lock()
	s.tenants = tenants
	s.users = users
	s.usersByEmail = usersByEmail
	s.memberships = memberships
	s.invitations = invitations
	s.invitationByDigest = invitationByDigest
	s.identityAudit = audits
	s.mu.Unlock()
	return nil
}

func (s *PersistentStore) beginIdentityWrite(ctx context.Context) (pgx.Tx, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, identityAdvisoryLock); err != nil {
		tx.Rollback(ctx)
		return nil, err
	}
	if err := s.loadIdentityFrom(ctx, tx); err != nil {
		tx.Rollback(ctx)
		return nil, err
	}
	return tx, nil
}

func (s *PersistentStore) abortIdentityWrite(ctx context.Context, tx pgx.Tx) {
	_ = tx.Rollback(ctx)
	_ = s.loadIdentity(ctx)
}

func (s *PersistentStore) finishIdentityWrite(ctx context.Context, tx pgx.Tx) error {
	if err := s.persistIdentityTx(ctx, tx); err != nil {
		s.abortIdentityWrite(ctx, tx)
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		_ = s.loadIdentity(ctx)
		return err
	}
	if err := s.saveCore(ctx); err != nil {
		return err
	}
	return nil
}

func (s *PersistentStore) persistIdentityTx(ctx context.Context, tx pgx.Tx) error {
	s.mu.RLock()
	tenants := make([]Tenant, 0, len(s.tenants))
	for _, item := range s.tenants {
		tenants = append(tenants, item)
	}
	users := make([]User, 0, len(s.users))
	for _, item := range s.users {
		users = append(users, item)
	}
	memberships := make([]Membership, 0, len(s.memberships))
	for _, item := range s.memberships {
		memberships = append(memberships, item)
	}
	invitations := make([]Invitation, 0, len(s.invitations))
	for _, item := range s.invitations {
		invitations = append(invitations, cloneInvitation(item))
	}
	audits := make([]IdentityAuditEvent, 0)
	for _, items := range s.identityAudit {
		audits = append(audits, items...)
	}
	s.mu.RUnlock()
	sort.SliceStable(audits, func(i, j int) bool { return audits[i].CreatedAt.Before(audits[j].CreatedAt) })

	for _, item := range tenants {
		if _, err := tx.Exec(ctx, `INSERT INTO tenants(id,name,mode,status,version,created_at,updated_at,disabled_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT(id) DO UPDATE SET name=excluded.name,mode=excluded.mode,status=excluded.status,version=excluded.version,updated_at=excluded.updated_at,disabled_at=excluded.disabled_at`,
			item.ID, item.Name, item.Mode, item.Status, item.Version, item.CreatedAt, item.UpdatedAt, item.DisabledAt); err != nil {
			return err
		}
	}
	for _, item := range users {
		if _, err := tx.Exec(ctx, `INSERT INTO users(id,email,display_name,status,version,created_at,updated_at,disabled_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT(id) DO UPDATE SET email=excluded.email,display_name=excluded.display_name,status=excluded.status,version=excluded.version,updated_at=excluded.updated_at,disabled_at=excluded.disabled_at`,
			item.ID, item.Email, item.DisplayName, item.Status, item.Version, item.CreatedAt, item.UpdatedAt, item.DisabledAt); err != nil {
			return err
		}
	}
	for _, item := range memberships {
		if _, err := tx.Exec(ctx, `INSERT INTO memberships(tenant_id,user_id,role,status,mfa_required,version,session_version,created_at,updated_at,disabled_at,removed_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
ON CONFLICT(tenant_id,user_id) DO UPDATE SET role=excluded.role,status=excluded.status,mfa_required=excluded.mfa_required,version=excluded.version,session_version=excluded.session_version,updated_at=excluded.updated_at,disabled_at=excluded.disabled_at,removed_at=excluded.removed_at`,
			item.TenantID, item.UserID, item.Role, item.Status, item.MFARequired, item.Version, item.SessionVersion,
			item.CreatedAt, item.UpdatedAt, item.DisabledAt, item.RemovedAt); err != nil {
			return err
		}
	}
	for _, item := range invitations {
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_invitations(id,tenant_id,email,role,token_digest,status,expires_at,created_at,accepted_at,revoked_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
ON CONFLICT(id) DO UPDATE SET token_digest=excluded.token_digest,status=excluded.status,expires_at=excluded.expires_at,accepted_at=excluded.accepted_at,revoked_at=excluded.revoked_at`,
			item.ID, item.TenantID, item.Email, item.Role, item.Digest, item.Status, item.ExpiresAt, item.CreatedAt, item.AcceptedAt, item.RevokedAt); err != nil {
			return err
		}
	}
	for _, item := range audits {
		if _, err := tx.Exec(ctx, `INSERT INTO audit_log(identity_event_id,tenant_id,actor_user_id,actor_role,action,resource_type,resource_id,reason,before_hash,after_hash,previous_hash,event_hash,created_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT(identity_event_id) WHERE identity_event_id IS NOT NULL DO NOTHING`,
			item.ID, item.TenantID, item.ActorUserID, item.ActorRole, item.Action, item.ResourceType, item.ResourceID,
			item.Reason, item.BeforeHash, item.AfterHash, item.PreviousHash, item.EventHash, item.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

func (s *PersistentStore) withIdentityRead(ctx context.Context, read func() error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.loadIdentity(ctx); err != nil {
		return err
	}
	return read()
}

func (s *PersistentStore) CreateTenant(ctx context.Context, actor Actor, name, mode, reason string) (Tenant, Membership, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.beginIdentityWrite(ctx)
	if err != nil {
		return Tenant{}, Membership{}, err
	}
	tenant, member, err := s.MemoryStore.CreateTenant(ctx, actor, name, mode, reason)
	if err != nil {
		s.abortIdentityWrite(ctx, tx)
		return Tenant{}, Membership{}, err
	}
	if err := s.finishIdentityWrite(ctx, tx); err != nil {
		return Tenant{}, Membership{}, err
	}
	return tenant, member, nil
}

func (s *PersistentStore) ListTenants(ctx context.Context, actor Actor) (items []Tenant, err error) {
	err = s.withIdentityRead(ctx, func() error {
		items, err = s.MemoryStore.ListTenants(ctx, actor)
		return err
	})
	return
}

func (s *PersistentStore) GetTenant(ctx context.Context, actor Actor, tenantID string) (item Tenant, err error) {
	err = s.withIdentityRead(ctx, func() error {
		item, err = s.MemoryStore.GetTenant(ctx, actor, tenantID)
		return err
	})
	return
}

func (s *PersistentStore) UpdateTenant(ctx context.Context, actor Actor, tenantID string, patch TenantPatch) (Tenant, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.beginIdentityWrite(ctx)
	if err != nil {
		return Tenant{}, err
	}
	item, err := s.MemoryStore.UpdateTenant(ctx, actor, tenantID, patch)
	if err != nil {
		s.abortIdentityWrite(ctx, tx)
		return Tenant{}, err
	}
	if err := s.finishIdentityWrite(ctx, tx); err != nil {
		return Tenant{}, err
	}
	if item.Status == "disabled" {
		s.mu.RLock()
		users := make([]string, 0)
		for _, member := range s.memberships {
			if member.TenantID == tenantID {
				users = append(users, member.UserID)
			}
		}
		s.mu.RUnlock()
		for _, userID := range users {
			if err := s.invalidateDistributedSessions(ctx, tenantID, userID); err != nil {
				return item, err
			}
		}
	}
	return item, nil
}

func (s *PersistentStore) CreateInvitation(ctx context.Context, actor Actor, tenantID, email string, role Role, expiresAt time.Time, reason string) (Invitation, string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.beginIdentityWrite(ctx)
	if err != nil {
		return Invitation{}, "", err
	}
	item, token, err := s.MemoryStore.CreateInvitation(ctx, actor, tenantID, email, role, expiresAt, reason)
	if err != nil {
		s.abortIdentityWrite(ctx, tx)
		return Invitation{}, "", err
	}
	if err := s.finishIdentityWrite(ctx, tx); err != nil {
		return Invitation{}, "", err
	}
	return item, token, nil
}

func (s *PersistentStore) ListInvitations(ctx context.Context, actor Actor, tenantID string) (items []Invitation, err error) {
	err = s.withIdentityRead(ctx, func() error {
		items, err = s.MemoryStore.ListInvitations(ctx, actor, tenantID)
		return err
	})
	return
}

func (s *PersistentStore) RevokeInvitation(ctx context.Context, actor Actor, tenantID, invitationID, reason string) (Invitation, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.beginIdentityWrite(ctx)
	if err != nil {
		return Invitation{}, err
	}
	item, err := s.MemoryStore.RevokeInvitation(ctx, actor, tenantID, invitationID, reason)
	if err != nil {
		s.abortIdentityWrite(ctx, tx)
		return Invitation{}, err
	}
	if err := s.finishIdentityWrite(ctx, tx); err != nil {
		return Invitation{}, err
	}
	return item, nil
}

func (s *PersistentStore) ResendInvitation(ctx context.Context, actor Actor, tenantID, invitationID, reason string, expiresAt time.Time) (Invitation, string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.beginIdentityWrite(ctx)
	if err != nil {
		return Invitation{}, "", err
	}
	item, token, err := s.MemoryStore.ResendInvitation(ctx, actor, tenantID, invitationID, reason, expiresAt)
	if err != nil {
		s.abortIdentityWrite(ctx, tx)
		return Invitation{}, "", err
	}
	if err := s.finishIdentityWrite(ctx, tx); err != nil {
		return Invitation{}, "", err
	}
	return item, token, nil
}

func (s *PersistentStore) AcceptInvitation(ctx context.Context, token, email, displayName string) (Membership, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.beginIdentityWrite(ctx)
	if err != nil {
		return Membership{}, err
	}
	item, acceptErr := s.MemoryStore.AcceptInvitation(ctx, token, email, displayName)
	if acceptErr != nil && !errors.Is(acceptErr, errExpired) {
		s.abortIdentityWrite(ctx, tx)
		return Membership{}, acceptErr
	}
	if err := s.finishIdentityWrite(ctx, tx); err != nil {
		return Membership{}, err
	}
	return item, acceptErr
}

func (s *PersistentStore) ListMembers(ctx context.Context, actor Actor, tenantID string) (items []Membership, err error) {
	err = s.withIdentityRead(ctx, func() error {
		items, err = s.MemoryStore.ListMembers(ctx, actor, tenantID)
		return err
	})
	return
}

func (s *PersistentStore) UpdateMembership(ctx context.Context, actor Actor, tenantID, userID string, patch MembershipPatch) (Membership, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.beginIdentityWrite(ctx)
	if err != nil {
		return Membership{}, err
	}
	item, err := s.MemoryStore.UpdateMembership(ctx, actor, tenantID, userID, patch)
	if err != nil {
		s.abortIdentityWrite(ctx, tx)
		return Membership{}, err
	}
	if err := s.finishIdentityWrite(ctx, tx); err != nil {
		return Membership{}, err
	}
	if err := s.invalidateDistributedSessions(ctx, tenantID, userID); err != nil {
		return item, err
	}
	return item, nil
}

func (s *PersistentStore) ListIdentityAudit(ctx context.Context, actor Actor, tenantID string) (items []IdentityAuditEvent, err error) {
	err = s.withIdentityRead(ctx, func() error {
		items, err = s.MemoryStore.ListIdentityAudit(ctx, actor, tenantID)
		return err
	})
	return
}

func (s *PersistentStore) IssueBrowserSession(ctx context.Context, actor Actor) (string, Actor, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.loadIdentity(ctx); err != nil {
		return "", Actor{}, err
	}
	return s.MemoryStore.IssueBrowserSession(ctx, actor)
}

func (s *PersistentStore) Authenticate(ctx context.Context, bearer string) (Actor, error) {
	actor, err := s.MemoryStore.Authenticate(ctx, bearer)
	if err != nil {
		return Actor{}, err
	}
	var role Role
	var sessionVersion int64
	err = s.pool.QueryRow(ctx, `SELECT m.role,m.session_version
FROM memberships m JOIN tenants t ON t.id=m.tenant_id JOIN users u ON u.id=m.user_id
WHERE m.tenant_id=$1 AND m.user_id=$2 AND m.status='active' AND t.status='active' AND u.status='active'`,
		actor.TenantID, actor.UserID).Scan(&role, &sessionVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Actor{}, errUnauthenticated
	}
	if err != nil {
		return Actor{}, err
	}
	actor.Role = role
	return actor, nil
}

func (s *PersistentStore) IssueCredentialGrant(ctx context.Context, binding GrantBinding, ttl time.Duration) (string, time.Time, error) {
	if _, err := s.activeMembershipFromDB(ctx, binding.TenantID, binding.UserID); err != nil {
		return "", time.Time{}, err
	}
	return s.MemoryStore.IssueCredentialGrant(ctx, binding, ttl)
}

func (s *PersistentStore) ConsumeCredentialGrant(ctx context.Context, token string, binding GrantBinding) (string, error) {
	if _, err := s.activeMembershipFromDB(ctx, binding.TenantID, binding.UserID); err != nil {
		return "", err
	}
	return s.MemoryStore.ConsumeCredentialGrant(ctx, token, binding)
}

func (s *PersistentStore) ListRouteCandidates(ctx context.Context, owner OwnerRef) ([]RouteCandidate, error) {
	if _, err := s.activeMembershipFromDB(ctx, owner.TenantID, owner.UserID); err != nil {
		return nil, err
	}
	return s.MemoryStore.ListRouteCandidates(ctx, owner)
}

func (s *PersistentStore) ListAdminTenants(ctx context.Context, actor Actor, tenantID string) (items []AdminTenant, err error) {
	err = s.withIdentityRead(ctx, func() error {
		items, err = s.MemoryStore.ListAdminTenants(ctx, actor, tenantID)
		return err
	})
	return
}

func (s *PersistentStore) activeMembershipFromDB(ctx context.Context, tenantID, userID string) (Membership, error) {
	var item Membership
	err := s.pool.QueryRow(ctx, `SELECT m.tenant_id::text,m.user_id::text,m.role,m.status,m.mfa_required,m.version,m.session_version,m.created_at,m.updated_at,m.disabled_at,m.removed_at
FROM memberships m JOIN tenants t ON t.id=m.tenant_id JOIN users u ON u.id=m.user_id
WHERE m.tenant_id=$1 AND m.user_id=$2 AND m.status='active' AND t.status='active' AND u.status='active'`,
		tenantID, userID).Scan(&item.TenantID, &item.UserID, &item.Role, &item.Status, &item.MFARequired, &item.Version,
		&item.SessionVersion, &item.CreatedAt, &item.UpdatedAt, &item.DisabledAt, &item.RemovedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Membership{}, errForbidden
	}
	return item, err
}
