# Data Reliability Acceptance

`static.test.mjs` validates the Stage 5 reliability contract without connecting
to production or changing application services. Runtime scripts add local
evidence for an isolated PostgreSQL restore and Redis AOF/fail-closed behavior.

The following remain blocked until a production-like environment exists:

- AC-082 PostgreSQL automatic failover under load.
- AC-083 Redis automatic failover and PostgreSQL ledger reconciliation.
- AC-084 production-encrypted backup/PITR and production RPO/RTO.
- AC-085 three-replica scaling, rolling update, and pool saturation testing.
