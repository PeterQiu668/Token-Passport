# Project Lessons

Capture repeated, evidence-backed pitfalls and prevention rules. Keep one-off
task notes in an execution plan instead.

## 2026-08 Review Decisions

- Free quota cannot be modeled as one token balance. One-time, daily-refill,
  rate-only, always-free and promotional entitlements produce different route
  and display behavior. Evidence: REV-002/003.
- Never sum token, request, neuron, character, second, image or minute quotas.
  Compare capacity only inside one dimension; unify only at `max_cost = 0`.
- Cascade routing and semantic cache are deferred to Release 1. Their interfaces
  are reserved now, but Release 0 prioritizes owner isolation and zero paid
  overrun evidence.
- A platform named in research is not production eligible until its official
  source, terms, training use, commercial use, reachability and review time are
  recorded.
- Protocol compatibility belongs in a canonical request/response core, while
  provider SDK/proxy code remains a replaceable transport adapter. Unsupported
  fields must fail explicitly; silent loss makes receipts and routing evidence
  unreliable.
- A consumer AI subscription is not an API entitlement or team capacity pool.
  Personal subscriptions stay `personal_only`; team relay requires member-owned
  credentials or an explicit organization/API authorization.
## 2026-08 Runtime Evidence

- A healthy local Mock loop is not production evidence. Release claims require durable restart behavior, atomic last-quota contention, fail-closed fault evidence, official SDK parsing, and capacity results on the contract hardware.
- Do not serialize every request on one PostgreSQL quota row. Keep Redis Lua as the atomic authority, attach a monotonic version, and coalesce PostgreSQL checkpoints so stale completions cannot overwrite newer state.
- Reuse outbound transports. Creating one transport per request destroys connection pooling and can dominate memory, handles, latency, and throughput.
- A short preload can guide optimization but cannot replace a formal soak. Hardware below the acceptance contract and P95 above threshold must keep the release gate open even when error rate and average throughput look acceptable.
- Services restarted together must tolerate bounded dependency warm-up such as Redis `LOADING`; retry within a fixed startup deadline and fail closed after it expires.

- Browser authentication must bind a unique tenant/user/role actor; caching one upstream session per role collapses same-role members and breaks credential isolation.
- Client role selectors are never an authorization input. Role and tenant come from the server session, while navigation filtering is only a usability layer over RBAC and ABAC.

- Static browser modules must not live under an authenticated `/api/*` namespace. The secure server must smoke-test `/` and every entry module before login.
- Resolve `import.meta.url` paths with `fileURLToPath`; raw URL pathnames retain `%20` on Windows and can make a valid build render blank.
- Every service Dockerfile must copy shared repository packages used by that service. Local `go test ./...` does not prove the image build context is complete.

## 2026-08 Deployment Lessons

- A runtime image must copy every module imported by its entrypoint. Assert those files in the Web smoke test; a successful frontend build alone cannot prove the final container can start.
- Gob persistence of `map[string]any` requires registration for dynamic nested concrete map types. Keep a round-trip regression whenever receipt evidence gains structured fields.
- On a constrained Docker Desktop builder, serialize Go package compilation with `GOMAXPROCS=1` and `-p=1`; still keep the formal load gate on its contracted 4 vCPU / 8GB environment.
- Exclude project-local toolchains, caches, virtual environments and vendored dependencies from repository secret scans so the gate measures owned source and finishes predictably.
