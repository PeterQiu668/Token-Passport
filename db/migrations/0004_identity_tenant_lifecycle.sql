BEGIN;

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

-- Release 0 legacy rows used an empty string before lifecycle states existed.
-- Normalize only that known sentinel; unknown non-empty states still fail the checks below.
UPDATE tenants SET status = 'active' WHERE status = '';
UPDATE users SET status = 'active' WHERE status = '';
UPDATE memberships SET status = 'active' WHERE status = '';

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'tenants_status_check') THEN
    ALTER TABLE tenants ADD CONSTRAINT tenants_status_check CHECK (status IN ('active','disabled'));
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'users_status_check') THEN
    ALTER TABLE users ADD CONSTRAINT users_status_check CHECK (status IN ('active','disabled'));
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'memberships_status_check') THEN
    ALTER TABLE memberships ADD CONSTRAINT memberships_status_check CHECK (status IN ('invited','active','disabled','removed'));
  END IF;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS users_normalized_email_uidx ON users (lower(email));
CREATE INDEX IF NOT EXISTS memberships_user_status_idx ON memberships (user_id, status);
CREATE INDEX IF NOT EXISTS memberships_tenant_role_status_idx ON memberships (tenant_id, role, status);

CREATE TABLE IF NOT EXISTS tenant_invitations (
  id uuid PRIMARY KEY,
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  email text NOT NULL,
  role text NOT NULL CHECK (role IN ('owner','admin','member')),
  token_digest bytea NOT NULL UNIQUE,
  status text NOT NULL CHECK (status IN ('pending','accepted','revoked','expired')),
  expires_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL,
  accepted_at timestamptz,
  revoked_at timestamptz,
  accepted_by_user_id uuid REFERENCES users(id),
  CHECK (octet_length(token_digest) = 32)
);

CREATE INDEX IF NOT EXISTS tenant_invitations_tenant_status_idx
  ON tenant_invitations (tenant_id, status, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS tenant_invitations_pending_email_uidx
  ON tenant_invitations (tenant_id, lower(email))
  WHERE status = 'pending';

ALTER TABLE audit_log
  ADD COLUMN IF NOT EXISTS identity_event_id uuid,
  ADD COLUMN IF NOT EXISTS actor_role text,
  ADD COLUMN IF NOT EXISTS previous_hash text,
  ADD COLUMN IF NOT EXISTS event_hash text;

CREATE UNIQUE INDEX IF NOT EXISTS audit_log_identity_event_uidx
  ON audit_log (identity_event_id)
  WHERE identity_event_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS audit_log_event_hash_uidx
  ON audit_log (event_hash)
  WHERE event_hash IS NOT NULL;

DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'audit_log_actor_role_check') THEN
    ALTER TABLE audit_log ADD CONSTRAINT audit_log_actor_role_check
      CHECK (actor_role IS NULL OR actor_role IN ('owner','admin','member','platform_ops'));
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'audit_log_before_hash_check') THEN
    ALTER TABLE audit_log ADD CONSTRAINT audit_log_before_hash_check
      CHECK (before_hash IS NULL OR before_hash ~ '^[0-9a-f]{64}$');
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'audit_log_after_hash_check') THEN
    ALTER TABLE audit_log ADD CONSTRAINT audit_log_after_hash_check
      CHECK (after_hash IS NULL OR after_hash ~ '^[0-9a-f]{64}$');
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'audit_log_previous_hash_check') THEN
    ALTER TABLE audit_log ADD CONSTRAINT audit_log_previous_hash_check
      CHECK (previous_hash IS NULL OR previous_hash = '' OR previous_hash ~ '^[0-9a-f]{64}$');
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'audit_log_event_hash_check') THEN
    ALTER TABLE audit_log ADD CONSTRAINT audit_log_event_hash_check
      CHECK (event_hash IS NULL OR event_hash ~ '^[0-9a-f]{64}$');
  END IF;
END $$;

CREATE OR REPLACE FUNCTION tp_reject_audit_mutation()
RETURNS trigger
LANGUAGE plpgsql
AS $$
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

COMMIT;

-- Rollback is additive-only: stop writers, back up the database, drop the two
-- append-only triggers and tenant_invitations, then remove only columns proven
-- unused by newer binaries. Do not remove audit rows during rollback.
