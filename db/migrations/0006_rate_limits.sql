BEGIN;

CREATE TABLE IF NOT EXISTS rate_limit_policies (
  id text PRIMARY KEY,
  tenant_id uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
  scope text NOT NULL CHECK (scope IN ('tenant','user','relay_key','ip','alias','connection')),
  scope_id text,
  metric text NOT NULL CHECK (metric IN ('requests','tokens','concurrent','sse_concurrent','request_bytes')),
  limit_value bigint NOT NULL CHECK (limit_value > 0),
  window_seconds integer NOT NULL CHECK (window_seconds BETWEEN 1 AND 86400),
  burst bigint NOT NULL DEFAULT 0 CHECK (burst >= 0),
  enabled boolean NOT NULL DEFAULT true,
  version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK (scope_id IS NULL OR length(scope_id) BETWEEN 1 AND 256)
);

CREATE UNIQUE INDEX IF NOT EXISTS rate_limit_policies_effective_idx
  ON rate_limit_policies (tenant_id, scope, COALESCE(scope_id, ''), metric, window_seconds, id);

CREATE INDEX IF NOT EXISTS rate_limit_policies_lookup_idx
  ON rate_limit_policies (tenant_id, enabled, scope, metric);

COMMENT ON TABLE rate_limit_policies IS
  'Source-of-truth policies projected to Gateway configuration; Redis stores only counters and leases.';
COMMENT ON COLUMN rate_limit_policies.scope_id IS
  'NULL applies to every resource in the scope; populated values target one user, Relay Key, IP digest, alias, or connection.';
COMMENT ON COLUMN rate_limit_policies.version IS
  'Monotonic policy version used by the control-plane projection.';

COMMIT;

-- Rollback (additive migration):
-- DROP TABLE IF EXISTS rate_limit_policies;
