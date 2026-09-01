BEGIN;

CREATE TABLE IF NOT EXISTS mfa_factors (
  id text PRIMARY KEY,
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  factor_type text NOT NULL CHECK (factor_type IN ('totp')),
  status text NOT NULL CHECK (status IN ('pending','active','disabled')),
  secret_ciphertext bytea NOT NULL,
  secret_nonce bytea NOT NULL,
  secret_key_version integer NOT NULL CHECK (secret_key_version > 0),
  last_used_step bigint NOT NULL DEFAULT -1,
  created_at timestamptz NOT NULL,
  verified_at timestamptz,
  disabled_at timestamptz,
  CHECK (octet_length(secret_ciphertext) >= 16),
  CHECK (octet_length(secret_nonce) >= 12)
);

ALTER TABLE mfa_factors
  ADD COLUMN IF NOT EXISTS enrollment_attempts integer NOT NULL DEFAULT 0
    CHECK (enrollment_attempts BETWEEN 0 AND 5);
ALTER TABLE mfa_factors DROP CONSTRAINT IF EXISTS mfa_factors_status_check;
ALTER TABLE mfa_factors ADD CONSTRAINT mfa_factors_status_check
  CHECK (status IN ('pending','active','disabled','blocked'));
CREATE UNIQUE INDEX IF NOT EXISTS mfa_factors_active_user_uidx
  ON mfa_factors (tenant_id, user_id)
  WHERE status IN ('pending','active');

CREATE TABLE IF NOT EXISTS mfa_challenges (
  id text PRIMARY KEY,
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  purpose text NOT NULL CHECK (purpose IN ('login','sensitive')),
  token_digest bytea NOT NULL UNIQUE,
  status text NOT NULL CHECK (status IN ('pending','consumed','expired','blocked')),
  attempts integer NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
  expires_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL,
  consumed_at timestamptz,
  CHECK (octet_length(token_digest) = 32)
);

CREATE INDEX IF NOT EXISTS mfa_challenges_user_status_idx
  ON mfa_challenges (tenant_id, user_id, status, expires_at DESC);

CREATE TABLE IF NOT EXISTS mfa_recovery_codes (
  id text PRIMARY KEY,
  factor_id text NOT NULL REFERENCES mfa_factors(id) ON DELETE CASCADE,
  code_digest bytea NOT NULL UNIQUE,
  created_at timestamptz NOT NULL,
  used_at timestamptz,
  CHECK (octet_length(code_digest) = 32)
);

CREATE TABLE IF NOT EXISTS mfa_verifications (
  id text PRIMARY KEY,
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  purpose text NOT NULL CHECK (purpose IN ('login','sensitive')),
  token_digest bytea NOT NULL UNIQUE,
  mfa_verified_at timestamptz NOT NULL,
  expires_at timestamptz NOT NULL,
  revoked_at timestamptz,
  CHECK (octet_length(token_digest) = 32),
  CHECK (expires_at > mfa_verified_at)
);

CREATE INDEX IF NOT EXISTS mfa_verifications_user_expiry_idx
  ON mfa_verifications (tenant_id, user_id, expires_at DESC)
  WHERE revoked_at IS NULL;

COMMIT;

-- Rollback is additive-only. Disable MFA writers, back up the database, then
-- drop these four tables in reverse dependency order. Production use remains
-- BLOCKED until the local AES-GCM key provider is replaced by KMS/Vault and
-- internal service authentication is protected by mTLS/workload identity.
