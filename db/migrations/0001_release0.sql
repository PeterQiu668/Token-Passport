BEGIN;

CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE tenants (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name text NOT NULL,
  mode text NOT NULL DEFAULT 'private_team' CHECK (mode IN ('personal','private_team')),
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE users (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  email text NOT NULL UNIQUE,
  display_name text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE memberships (
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role text NOT NULL CHECK (role IN ('owner','admin','member','platform_ops')),
  PRIMARY KEY (tenant_id,user_id)
);

CREATE TABLE relay_keys (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  name text NOT NULL,
  digest bytea NOT NULL UNIQUE,
  prefix text NOT NULL,
  fingerprint text NOT NULL,
  last_four char(4) NOT NULL,
  max_cost_microunits bigint NOT NULL DEFAULT 0 CHECK (max_cost_microunits = 0),
  revoked_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE provider_registry (
  id text PRIMARY KEY,
  document jsonb NOT NULL,
  lifecycle text NOT NULL CHECK (lifecycle IN ('candidate','active','paused','ended','blocked')),
  reviewed_at timestamptz NOT NULL,
  source_hash text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE connections (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  provider_id text NOT NULL REFERENCES provider_registry(id),
  name text NOT NULL,
  credential_ciphertext bytea NOT NULL,
  credential_nonce bytea NOT NULL,
  credential_key_version integer NOT NULL,
  credential_fingerprint text NOT NULL,
  authorization_scope text NOT NULL CHECK (authorization_scope IN ('personal_only','member_owned','organization_api')),
  pooling_allowed boolean NOT NULL DEFAULT false CHECK (pooling_allowed = false),
  status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','active','needs_repair','revoked')),
  verified_at timestamptz,
  revoked_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE quota_snapshots (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  connection_id uuid NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
  quota_type text NOT NULL CHECK (quota_type IN ('one_time','daily_refill','rate_only','always_free','promo')),
  dimension text NOT NULL CHECK (dimension IN ('tokens','requests','characters','neurons','seconds','images','minutes','concurrent')),
  remaining numeric,
  limit_value numeric,
  reserved numeric NOT NULL DEFAULT 0,
  confidence text NOT NULL CHECK (confidence IN ('measured','documented','inferred','unknown')),
  source_url text,
  reset_at timestamptz,
  reset_timezone text,
  valid_until timestamptz,
  observed_at timestamptz NOT NULL DEFAULT now(),
  CHECK (remaining IS NULL OR remaining >= 0),
  CHECK (reserved >= 0)
);

CREATE TABLE reservations (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  request_id text NOT NULL,
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  connection_id uuid NOT NULL REFERENCES connections(id),
  dimension text NOT NULL,
  amount numeric NOT NULL CHECK (amount > 0),
  state text NOT NULL CHECK (state IN ('reserved','dispatched','settled','released','expired')),
  expires_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  settled_at timestamptz,
  UNIQUE (request_id,connection_id)
);

CREATE TABLE receipts (
  request_id text PRIMARY KEY,
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  model_alias text NOT NULL,
  status text NOT NULL CHECK (status IN ('succeeded','failed','blocked','cancelled')),
  route jsonb NOT NULL DEFAULT '{}'::jsonb,
  usage jsonb NOT NULL DEFAULT '{}'::jsonb,
  attempts jsonb NOT NULL DEFAULT '[]'::jsonb,
  cost_microunits bigint NOT NULL DEFAULT 0 CHECK (cost_microunits = 0),
  error_code text,
  created_at timestamptz NOT NULL DEFAULT now(),
  completed_at timestamptz
);

CREATE TABLE audit_log (
  id bigserial PRIMARY KEY,
  tenant_id uuid,
  actor_user_id uuid,
  action text NOT NULL,
  resource_type text NOT NULL,
  resource_id text NOT NULL,
  reason text,
  before_hash text,
  after_hash text,
  trace_id text,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX quota_connection_observed_idx ON quota_snapshots(connection_id, observed_at DESC);
CREATE INDEX reservation_tenant_state_idx ON reservations(tenant_id,state,expires_at);
CREATE INDEX receipts_owner_created_idx ON receipts(tenant_id,user_id,created_at DESC);
CREATE INDEX audit_tenant_created_idx ON audit_log(tenant_id,created_at DESC);

COMMIT;
