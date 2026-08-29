CREATE TABLE IF NOT EXISTS tp_runtime_core (
  namespace text PRIMARY KEY,
  payload bytea NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  version bigint NOT NULL DEFAULT 0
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
  updated_at timestamptz NOT NULL DEFAULT now()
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
