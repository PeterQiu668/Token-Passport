# Release 0 Infrastructure

The base `compose.yaml` is optimized for local verification. Apply the hardened
override only after the base stack is healthy:

```powershell
docker compose -f compose.yaml -f infra/compose.hardened.yaml up -d --build
```

The override drops Linux capabilities, prevents privilege escalation and makes
application filesystems read-only. PostgreSQL and Redis keep named volumes and
are intentionally not included in the read-only override.

Release 0 has no ingress from the public internet. Only ports 3000, 8080 and the
mock provider development port are published. Control, policy, transport,
PostgreSQL and Redis stay on the private Compose network.
