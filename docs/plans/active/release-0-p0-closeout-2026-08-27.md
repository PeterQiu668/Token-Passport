# Release 0 P0 Closeout

- Owner: lead Codex agent
- Started: 2026-08-27
- Updated: 2026-08-28
- Scope: private personal/small-team BYOK Release 0 only
- Excluded: public registration, payment, credential pooling, subscription sharing, quota resale

## Outcome

The local Mock vertical slice is now a testable P0 candidate with PostgreSQL and Redis hot paths, atomic free-quota reservations, official SDK compatibility, restart evidence, a six-step Copilot setup flow, and machine-readable release evidence. Production release remains blocked by formal capacity, real-provider, security-infrastructure, and license gates.

## Acceptance Status

- [x] Existing Go, contract, registry, security, secret-scan, Web, and three-protocol checks pass.
- [x] Management endpoints enforce server-side role and tenant boundaries.
- [x] PostgreSQL and Redis are mandatory runtime paths.
- [x] Redis Lua provides atomic reserve/dispatch/settle/release/expiry behavior.
- [x] 200-way last-quota contention finishes without overspend.
- [x] Relay Keys and receipts survive the required service restart.
- [x] Redis failure stops before upstream dispatch.
- [x] PostgreSQL/Redis startup uses bounded retry and survives simultaneous stack restart.
- [x] Official OpenAI and Anthropic SDK tests pass for stream and non-stream flows.
- [x] Desktop/mobile Copilot guides a novice through the local 6-step closed loop.
- [x] SBOM output is reproducible and secret-free.
- [ ] Formal 500 RPS / 10min and 1,000 SSE / 10min pass on 4 vCPU / 8GB.
- [ ] Two user-owned real providers pass minimal calls without storing secrets.
- [ ] Production KMS/Vault, auth, mTLS, recovery, and license gates close.

## Workstreams

1. Control-plane persistence, admin API, RBAC and ABAC: P0 complete.
2. PostgreSQL persistence and Redis reservation state machine: P0 complete.
3. Protocol endpoints, strict Mock adapters, official SDK and fault injection: P0 complete.
4. Web console and Copilot novice setup flow: P0 complete.
5. Formal capacity and real-provider release gates: open.

## Evidence Log

- Current baseline: `output/release0-verification.md`.
- Final Quick gate: `output/release-gate/release0-quick-20260828-075008.json`.
- Atomic quota: `output/quota/quota-race-20260828-022327.json`.
- Redis fail closed: `output/faults/redis-failclosed-20260828-023628.json`.
- Restart consistency: `output/restart/restart-consistency-20260828-075054.json`.
- Official SDK: `output/sdk/official-sdk-smoke-20260827-183716.json` (20/20).
- Browser: Copilot 6/6, receipt succeeded, no horizontal overflow, zero console errors.
- Best 30-second preload: `output/load/nonstream-20260828-023020.json`; P95 3.088s means the formal capacity gate remains open.
- Current Docker memory limit is about 1.917 GiB, below the 8GB acceptance contract.
- Real-provider acceptance remains blocked until two user-owned keys are supplied through local secret injection. No secret may enter the repository, report, screenshot, or chat.
- License gate remains closed for 13 unknown licenses and reciprocal-license distribution review.

## Durable Design Decisions

- Redis is the atomic quota authority; PostgreSQL receives monotonic-version checkpoints and durable reservations/receipts.
- A Redis error fails closed before transport dispatch.
- Database/Redis startup errors retry only within a two-minute bound; expiry still fails startup closed.
- Relay Key storage contains digest/prefix/fingerprint/last-four only; plaintext is one-time display.
- The Web bridge clears stale Relay Keys after a 401 and returns the Copilot to the regeneration step.
- Receipt UI reads the recent bounded cache; PostgreSQL remains the durable full source.
- Scout release writes stay disabled until human review.
