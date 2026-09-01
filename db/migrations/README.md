# Migration Allocation

Migration numbers are allocated only by the Lead Agent.

| Number | Owner | Scope | Rollback requirement |
|---|---|---|---|
| 0001 | Release 0 | Base tenant, user, membership and relay schema | Historical baseline |
| 0002 | Registry | Registry research lifecycle | Historical baseline |
| 0003 | Runtime | PostgreSQL/Redis hot-path persistence | Historical baseline |
| 0004 | IAM/Tenant Agent | Tenant, user, membership and invitation lifecycle | Additive down migration or restore note |
| 0005 | Session/MFA Agent | Distributed sessions, MFA factors and recovery codes | Additive down migration or restore note |
| 0006 | Rate/Backpressure Agent | Hierarchical rate policies and concurrency limits | Additive down migration or restore note |
| 0007 | Provider Reliability Agent | Provider health, rate windows and breaker checkpoints | Reserved |
| 0008 | Data Reliability Agent | Outbox and append-only audit hardening | Reserved |

No Agent may reuse, renumber or edit another owner's migration. A migration
that destroys or rewrites populated data requires an approved backup and a
documented restore rehearsal before execution.
