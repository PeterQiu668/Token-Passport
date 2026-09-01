# Stage 5 Data Reliability

This directory contains non-production reference configuration for the Stage 5
data reliability gate. It does not claim that a production HA topology exists.

## Files

- `reliability-policy.json` defines measurable backup, pool, durability, and
  replica requirements.
- `ha-topology.json` defines the minimum production topology to be verified by
  a later deployment exercise.
- `compose.data-reliability.yaml` is a local Compose override for explicit
  PostgreSQL timeouts and Redis AOF policy. It is not an HA deployment.

## Local use

Run the checks from the repository root:

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\data\Test-DataReliabilityConfig.ps1
powershell -ExecutionPolicy Bypass -File .\scripts\data\Invoke-PostgresBackupRestore.ps1
powershell -ExecutionPolicy Bypass -File .\scripts\data\Test-RedisReliability.ps1
```

The backup drill restores only into a generated `passport_restore_*` database.
It never removes a Docker volume and refuses production-looking database names.
Production encryption, PITR, automatic failover, and multi-replica runtime
evidence remain blocked until production-like infrastructure is available.
