# Stage 2 Acceptance Archive

- Gate execution: 2026-09-01 08:42:23 Asia/Shanghai
- Execution count for this closeout: 1
- Result: PASS
- Redis: isolated redis:8-alpine, Redis 8.10.1, loopback-only ephemeral port
- Temporary container remaining: none
- Sensitive evidence matches: 0
- Plaintext credentials recorded: false

## Acceptance

| Acceptance | Result | Evidence |
|---|---|---|
| AC-069 | PASS | Real Redis atomic competition for tenant, user, relay_key, IP, alias, and connection; distributed concurrency recovery; Redis failure closed before route selection |
| AC-070 | PASS | Strictest matching policy selected; HTTP 429 includes Retry-After and policy/scope explanation |
| AC-071 | PASS | Request body returns 413; bounded concurrency; SSE client cancellation leaves zero active Redis leases |

## Evidence Integrity

| File | SHA256 |
|---|---|
| go-test-20260901-084223.jsonl | B740FA11850A416A23826C4F6153AC6ADF649E5A4D4A48F9FE3C904BC9A41F78 |
| go-vet-20260901-084223.txt | D2153BF2C1FB34AC0D9118C88E60E4CCC71FD83BFD857893B8FDF9ECF121678F |
| stage2-gate-20260901-084223.json | 4877C882A22EE0AB6EBA6796BF3DBF5E60C278F3CD88051C9ACB421282D07176 |

## Boundary

This archive closes Stage 2 admission-control acceptance only. It makes no Stage 7 capacity claim. The 4 vCPU / 8 GB curves, 500 RPS ten-minute run, 1,000 SSE ten-minute run, and two-hour soak remain Stage 7 work.
