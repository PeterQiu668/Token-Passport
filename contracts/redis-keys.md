# Redis Key Contract

All identifiers are opaque IDs. Raw Relay Keys and provider credentials are
never part of a Redis key or value.

| Purpose | Key | Value / operation | TTL |
|---|---|---|---|
| Relay-key cache | `tp:auth:v1:{digest_prefix}` | encrypted owner/auth projection | 60s |
| Quota reserve | `tp:quota:v1:{tenant}:{connection}:{dimension}:{window}` | Lua atomic remaining/reserved counters | window + 60s |
| Reservation | `tp:reservation:v1:{reservation_id}` | tenant, connection, amount, status | request deadline + 60s |
| Concurrency | `tp:concurrency:v1:{connection}` | sorted set of leases | lease deadline + 30s |
| Rate state | `tp:rate:v1:{connection}:{limit}` | token bucket/window state | 2 x provider window |
| Circuit breaker | `tp:breaker:v1:{connection}:{model}` | closed/open/half_open and counters | 24h |
| Credential grant | `tp:grant:v1:{grant_digest}` | encrypted binding projection, GETDEL only | <=30s |
| Idempotency | `tp:idempotency:v1:{tenant}:{key_digest}` | request id and response state | 24h |

Free-only dispatch fails closed when reserve or credential-grant state cannot be
read atomically. No caller may infer another tenant ID from Redis errors.
