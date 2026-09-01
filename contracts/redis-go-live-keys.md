# Redis Go-Live Key Contract

All keys start with `tp:{environment}:`. Raw session, Relay, invitation and
provider tokens never appear in a key or value. Digest values use a domain
separated HMAC, not a plain hash.

| Purpose | Key | Value / operation | TTL |
|---|---|---|---|
| Web session | `tp:{env}:session:v1:{session_digest}` | encrypted session projection | session TTL |
| User sessions | `tp:{env}:user-sessions:v1:{tenant}:{user}` | set of session digests | longest session TTL |
| Session version | `tp:{env}:session-version:v1:{tenant}:{user}` | monotonic invalidation version | no expiry |
| Login rate | `tp:{env}:login-rate:v1:{ip_digest}:{email_digest}` | atomic counter/window | 2 x window |
| Rate limit | `tp:{env}:limit:v1:{tenant}:{scope}:{scope_digest}:{metric}:{window}` | Lua counter/token bucket | 2 x window |
| Concurrency | `tp:{env}:concurrency:v2:{tenant}:{scope}:{scope_digest}` | sorted-set leases | lease + 30s |
| Breaker | `tp:{env}:breaker:v2:{tenant}:{connection}:{model}` | state, failures, retry_at | 24h |

The effective request limit is the most restrictive matching enabled policy.
All increments, lease acquisition and release are atomic. Redis failure fails
closed for authentication, free quota, concurrency and protected mutations.
