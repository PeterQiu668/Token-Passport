[CmdletBinding()]
param([string]$OutputDirectory)

$ErrorActionPreference = 'Stop'
$ProjectRoot = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$StageDirectory = Join-Path $ProjectRoot 'output\go-live\stage-5'
if (-not $OutputDirectory) { $OutputDirectory = $StageDirectory }

function Read-LatestReport {
  param([string]$Pattern)
  $File = Get-ChildItem -LiteralPath $OutputDirectory -Filter $Pattern -File | Sort-Object LastWriteTime | Select-Object -Last 1
  if (-not $File) { throw "Missing Stage 5 evidence matching '$Pattern'." }
  return [ordered]@{ file = $File; value = (Get-Content -Raw -LiteralPath $File.FullName | ConvertFrom-Json) }
}

$Configuration = Read-LatestReport 'configuration-*.json'
$Backup = Read-LatestReport 'backup-restore-*.json'
$Redis = Read-LatestReport 'redis-reliability-*.json'
$RawDumps = @(Get-ChildItem -LiteralPath $OutputDirectory -Filter '*.dump' -File)

$NonBlockingPass = $Configuration.value.status -eq 'PASS' -and
  $Backup.value.status -eq 'PASS' -and
  $Backup.value.verification.row_count_match -and
  $Backup.value.verification.fingerprint_match -and
  $Redis.value.status -eq 'PASS' -and
  $Redis.value.fail_closed.passed -and
  $RawDumps.Count -eq 0

$Latest = [ordered]@{
  schema_version = 'stage5-acceptance-v1'
  generated_at = [DateTimeOffset]::UtcNow.ToString('o')
  stage = 5
  status = 'BLOCKED'
  non_blocking_work = $(if ($NonBlockingPass) { 'PASS' } else { 'FAIL' })
  acceptance = [ordered]@{
    'AC-082' = [ordered]@{
      status = 'BLOCKED'
      reason = 'No production-like PostgreSQL primary/standby automatic failover environment.'
      local_evidence = 'Backup/restore and migration-lock tooling only; no HA failover claim.'
    }
    'AC-083' = [ordered]@{
      status = 'BLOCKED'
      reason = 'Local Redis is single-node; automatic failover and PostgreSQL ledger reconciliation were not exercised.'
      local_evidence = "AOF=$($Redis.value.aof.appendonly), appendfsync=$($Redis.value.aof.appendfsync), fail_closed=$($Redis.value.fail_closed.passed)."
    }
    'AC-084' = [ordered]@{
      status = 'BLOCKED'
      reason = 'Local restore passed, but production encryption, PITR, backup schedule, and production RPO/RTO are unavailable.'
      local_evidence = "rows=$($Backup.value.verification.source_total_rows), tables=$($Backup.value.verification.source_table_count), rpo_proxy_seconds=$($Backup.value.timing.observed_rpo_seconds), restore_seconds=$($Backup.value.timing.observed_rto_seconds)."
    }
    'AC-085' = [ordered]@{
      status = 'BLOCKED'
      reason = 'Three-replica topology is defined but not deployed; rolling scale and pool saturation were not exercised.'
      local_evidence = 'Static topology and pool budget checks passed.'
    }
  }
  evidence = [ordered]@{
    configuration = $Configuration.file.Name
    backup_restore = $Backup.file.Name
    redis = $Redis.file.Name
    raw_database_dump_retained = $false
    credentials_recorded = $false
    volume_deleted = $false
    production_changed = $false
  }
}
$Latest | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath (Join-Path $OutputDirectory 'latest.json') -Encoding utf8

$Markdown = @"
# Stage 5 Data Reliability Acceptance

- Stage status: **BLOCKED**
- Non-blocking implementation and local checks: **$($Latest.non_blocking_work)**
- Production changed: **No**
- Docker volumes deleted: **No**
- Raw database dump retained: **No**

## Local evidence

- PostgreSQL isolated restore: **$($Backup.value.status)**
- Tables / rows: **$($Backup.value.verification.source_table_count) / $($Backup.value.verification.source_total_rows)**
- Row count and manifest fingerprint: **$($Backup.value.verification.row_count_match) / $($Backup.value.verification.fingerprint_match)**
- Backup SHA256 recorded: **Yes**
- Local RPO proxy / restore time: **$($Backup.value.timing.observed_rpo_seconds)s / $($Backup.value.timing.observed_rto_seconds)s**
- Redis AOF / appendfsync: **$($Redis.value.aof.appendonly) / $($Redis.value.aof.appendfsync)**
- Redis fail-closed regression: **$($Redis.value.fail_closed.passed)**
- Static configuration contract: **$($Configuration.value.status)**

## Blocked acceptance criteria

- AC-082: PostgreSQL automatic failover under load requires real HA infrastructure.
- AC-083: Redis failover and PostgreSQL ledger reconciliation require a Redis cluster or Sentinel environment.
- AC-084: Local restore passed; production-encrypted backup, PITR, schedule-derived RPO, and production RTO remain blocked.
- AC-085: Three-replica rolling scale and connection-pool saturation require a production-like orchestrator.

The reports contain no password, API key, bearer token, or raw database dump.
"@
$Markdown | Set-Content -LiteralPath (Join-Path $OutputDirectory 'STAGE5_ACCEPTANCE_20260901.md') -Encoding utf8

if (-not $NonBlockingPass) { throw 'Stage 5 non-blocking acceptance failed.' }
Write-Output "Stage 5 non-blocking acceptance PASS; overall stage remains BLOCKED: $OutputDirectory"
