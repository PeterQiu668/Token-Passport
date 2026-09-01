# Stage 6 SLO Contract

## Scope

This contract separates Passport-owned availability from external Provider
availability. Provider failures remain visible, but they do not consume the
Passport service error budget unless Passport routed, retried, or classified
the request incorrectly.

## Service Level Indicators

| SLI | Numerator / denominator | Required dimensions |
|---|---|---|
| Passport availability | successful or contract-valid client/provider responses / eligible requests | release, region, route class |
| Gateway overhead | ingress-to-dispatch and upstream-return-to-egress duration | streaming, protocol, route class |
| Provider availability | successful Provider attempts / Provider attempts | provider, model family, error class |
| SSE completion | cleanly completed streams / accepted streams | route class, disconnect class |
| Reservation safety | oversells and settlement mismatches | tenant hash, quota type |
| Security isolation | denied cross-tenant or replay attempts | event class only |

Tenant and user dimensions MUST be one-way hashed before export. Provider error
messages, model input/output, tool arguments, URL query strings, credentials,
cookies, authorization headers, Relay Keys, MFA material and raw account IDs
MUST NOT be collected.

## Beta SLO

Rolling window: 7 days. Minimum traffic floor: 1,000 eligible requests.

| Objective | Target | Burn alert |
|---|---:|---|
| Passport availability | 99.5% | 14.4x for 5m/1h or 6x for 30m/6h |
| Gateway overhead P95 | <= 75 ms | over target for 10m |
| SSE clean completion, excluding client cancellation | >= 99.0% | below target for 10m |
| Oversell, cross-tenant disclosure, post-lock route switch | 0 | immediate P1 |
| Telemetry secret/body exposure | 0 | immediate P1 and telemetry quarantine |

## General Availability SLO

Rolling window: 30 days. This objective is NOT active until Stage 7 capacity and
Stage 8 release gates pass.

| Objective | Target | Burn alert |
|---|---:|---|
| Passport availability | 99.9% | 14.4x for 5m/1h or 6x for 30m/6h |
| Gateway overhead P95 | <= 30 ms on the approved 4 vCPU / 8 GB profile | over target for 10m |
| SSE clean completion, excluding client cancellation | >= 99.5% | below target for 10m |
| Oversell, cross-tenant disclosure, post-lock route switch | 0 | immediate P1 |
| Telemetry secret/body exposure | 0 | immediate P1 and telemetry quarantine |

## Accounting Rules

- Eligible requests exclude explicit client cancellation and requests rejected
  before admission for a documented client contract violation.
- Passport 5xx, internal timeout, incorrect retry, incorrect fallback and lost
  receipt consume the Passport error budget.
- Provider 429/5xx/timeouts are charged to the Provider SLI when Passport honors
  the routing contract. They consume the Passport budget if Passport hides,
  retries unsafely, or misclassifies them.
- No SLO is claimed from static configuration alone. Alert delivery, dashboard
  queries and production traffic evidence remain separate acceptance gates.
