[CmdletBinding()]
param([string]$OutputDirectory)

$ErrorActionPreference = 'Stop'
$ProjectRoot = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$StageDirectory = Join-Path $ProjectRoot 'output\go-live\stage-5'
if (-not $OutputDirectory) { $OutputDirectory = $StageDirectory }
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null

$PolicyPath = Join-Path $ProjectRoot 'infra\data\reliability-policy.json'
$TopologyPath = Join-Path $ProjectRoot 'infra\data\ha-topology.json'
$OverridePath = Join-Path $ProjectRoot 'infra\data\compose.data-reliability.yaml'
$ComposePath = Join-Path $ProjectRoot 'compose.yaml'
$MigrationScriptPath = Join-Path $ProjectRoot 'scripts\data\Invoke-PostgresMigrationsLocked.ps1'
$Policy = Get-Content -Raw $PolicyPath | ConvertFrom-Json
$Topology = Get-Content -Raw $TopologyPath | ConvertFrom-Json
$Override = Get-Content -Raw $OverridePath
$Compose = Get-Content -Raw $ComposePath
$MigrationScript = Get-Content -Raw $MigrationScriptPath

$Checks = [ordered]@{
  backup_sha256_required = $Policy.postgres.backup_hash -eq 'SHA256'
  isolated_restore_required = $Policy.postgres.restore_target -eq 'generated_isolated_database'
  rpo_target_is_15_minutes = [int]$Policy.postgres.rpo_target_seconds -le 900
  rto_target_is_60_minutes = [int]$Policy.postgres.rto_target_seconds -le 3600
  migration_advisory_lock = $MigrationScript -match 'pg_advisory_lock' -and $MigrationScript -match 'pg_advisory_unlock' -and $MigrationScript -match 'ON_ERROR_STOP'
  migration_refuses_shared_target = $MigrationScript -match 'production-looking or shared database target'
  pool_budget_valid = ([int]$Policy.postgres.pool.application_max_connections_per_replica * [int]$Policy.postgres.pool.minimum_data_plane_replicas + [int]$Policy.postgres.pool.reserved_connections) -le [int]$Policy.postgres.pool.max_connections
  postgres_timeouts_explicit = $Override -match 'statement_timeout=30000' -and $Override -match 'idle_in_transaction_session_timeout=30000' -and $Override -match 'lock_timeout=5000'
  redis_aof_base_enabled = $Compose -match '(?s)redis:.*?--appendonly.*?yes'
  redis_aof_everysec_explicit = $Override -match '(?s)--appendfsync\s*\r?\n\s*- everysec'
  redis_volume_present = $Compose -match 'passport-redis:/data'
  three_replica_contract = @($Topology.data_plane | Where-Object { [int]$_.minimum_replicas -ge 3 -and $_.stateless_required }).Count -eq 4
  postgres_ha_contract = [int]$Topology.postgres.minimum_instances -ge 3 -and $Topology.postgres.automatic_failover_required
  redis_ha_contract = [int]$Topology.redis.minimum_data_nodes -ge 3 -and $Topology.redis.automatic_failover_required
  production_operations_forbidden = -not $Policy.evidence.allow_production_operations
  volume_deletion_forbidden = -not $Policy.evidence.allow_volume_deletion
}
$Passed = @($Checks.GetEnumerator() | Where-Object { -not $_.Value }).Count -eq 0
$Stamp = [DateTimeOffset]::UtcNow.ToString('yyyyMMdd-HHmmss')
$ReportPath = Join-Path $OutputDirectory "configuration-$Stamp.json"
[ordered]@{
  schema_version = 'stage5-data-configuration-v1'
  status = $(if ($Passed) { 'PASS' } else { 'FAIL' })
  checked_at = [DateTimeOffset]::UtcNow.ToString('o')
  checks = $Checks
  runtime_boundaries = [ordered]@{
    postgres_ha = 'BLOCKED_NOT_DEPLOYED'
    redis_ha = 'BLOCKED_NOT_DEPLOYED'
    three_replica_data_plane = 'BLOCKED_NOT_DEPLOYED'
    production_pool_saturation = 'BLOCKED_NO_PRODUCTION_LIKE_LOAD'
  }
  safety = [ordered]@{
    credentials_recorded = $false
    production_changed = $false
    volume_deleted = $false
  }
} | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath $ReportPath -Encoding utf8

if (-not $Passed) { throw "Data reliability configuration check failed. See $ReportPath" }
Write-Output "Data reliability configuration PASS: $ReportPath"
