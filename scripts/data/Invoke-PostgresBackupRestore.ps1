[CmdletBinding()]
param(
  [string]$SourceDatabase = 'passport',
  [string]$DatabaseUser = 'passport',
  [string]$ContainerId,
  [string]$OutputDirectory,
  [switch]$KeepIsolatedDatabase
)

$ErrorActionPreference = 'Stop'
$ProjectRoot = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$StageDirectory = Join-Path $ProjectRoot 'output\go-live\stage-5'
if (-not $OutputDirectory) { $OutputDirectory = $StageDirectory }
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$OutputDirectory = (Resolve-Path $OutputDirectory).Path
if (-not $OutputDirectory.StartsWith($StageDirectory, [System.StringComparison]::OrdinalIgnoreCase)) {
  throw 'Evidence must stay under output/go-live/stage-5.'
}
if ($SourceDatabase -match '(?i)production|prod') {
  throw 'This local drill refuses production-looking database names.'
}
if ($SourceDatabase -notmatch '^[a-zA-Z0-9_]+$' -or $DatabaseUser -notmatch '^[a-zA-Z0-9_]+$') {
  throw 'Database and user names must contain only letters, numbers, and underscores.'
}

if (-not $ContainerId) {
  $ContainerId = (& docker compose -f (Join-Path $ProjectRoot 'compose.yaml') ps -q postgres).Trim()
}
if (-not $ContainerId) { throw 'PostgreSQL container is unavailable.' }

$Policy = Get-Content -Raw (Join-Path $ProjectRoot 'infra\data\reliability-policy.json') | ConvertFrom-Json
$StartedAt = [DateTimeOffset]::UtcNow
$Stamp = $StartedAt.ToString('yyyyMMdd-HHmmss')
$RestoreDatabase = "passport_restore_$($StartedAt.ToString('yyyyMMddHHmmss'))"
$BackupName = "stage5-$Stamp.dump"
$ContainerBackup = "/tmp/$BackupName"
$BackupPath = Join-Path $OutputDirectory $BackupName
$ReportPath = Join-Path $OutputDirectory "backup-restore-$Stamp.json"

function Invoke-PsqlScalar {
  param([string]$Database, [string]$Sql)
  $Value = & docker exec $ContainerId psql -X -v ON_ERROR_STOP=1 -U $DatabaseUser -d $Database -Atc $Sql
  if ($LASTEXITCODE -ne 0) { throw "PostgreSQL query failed for database '$Database'." }
  return (($Value | Out-String).Trim())
}

function Get-DatabaseManifest {
  param([string]$Database)
  $TablesText = Invoke-PsqlScalar -Database $Database -Sql "SELECT tablename FROM pg_tables WHERE schemaname='public' ORDER BY tablename;"
  $Tables = @($TablesText -split "`r?`n" | Where-Object { $_ })
  $Rows = @()
  foreach ($Table in $Tables) {
    if ($Table -notmatch '^[a-zA-Z0-9_]+$') { throw "Unsafe table name '$Table'." }
    $Sql = "SELECT count(*)::bigint || '|' || md5(coalesce(sum((('x' || substr(row_hash, 1, 16))::bit(64)::bigint)::numeric), 0)::text || ':' || coalesce(sum((('x' || substr(row_hash, 17, 16))::bit(64)::bigint)::numeric), 0)::text) FROM (SELECT md5(row_to_json(t)::text) AS row_hash FROM public.`"$Table`" t) hashed;"
    $Result = Invoke-PsqlScalar -Database $Database -Sql $Sql
    $Parts = $Result -split '\|', 2
    $Rows += [ordered]@{ table = $Table; rows = [int64]$Parts[0]; fingerprint = $Parts[1] }
  }
  $TotalRows = [int64]0
  foreach ($Row in $Rows) {
    $TotalRows += [int64]$Row['rows']
  }
  $Canonical = ($Rows | ForEach-Object { "$($_.table)|$($_.rows)|$($_.fingerprint)" }) -join "`n"
  $Bytes = [System.Text.Encoding]::UTF8.GetBytes($Canonical)
  $Hasher = [System.Security.Cryptography.SHA256]::Create()
  try {
    $ManifestHash = ([BitConverter]::ToString($Hasher.ComputeHash($Bytes))).Replace('-', '').ToLowerInvariant()
  }
  finally { $Hasher.Dispose() }
  return [ordered]@{
    tables = $Rows
    table_count = $Rows.Count
    total_rows = $TotalRows
    manifest_sha256 = $ManifestHash
  }
}

$CreatedRestore = $false
try {
  $BackupStartedAt = [DateTimeOffset]::UtcNow
  & docker exec $ContainerId sh -c "pg_dump -U $DatabaseUser -d $SourceDatabase --format=custom --no-owner --no-privileges --file=$ContainerBackup"
  if ($LASTEXITCODE -ne 0) { throw 'pg_dump failed.' }
  & docker cp "${ContainerId}:$ContainerBackup" $BackupPath | Out-Null
  if ($LASTEXITCODE -ne 0) { throw 'docker cp failed.' }
  $BackupCompletedAt = [DateTimeOffset]::UtcNow
  $BackupHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $BackupPath).Hash.ToLowerInvariant()

  $Exists = Invoke-PsqlScalar -Database 'postgres' -Sql "SELECT count(*) FROM pg_database WHERE datname='$RestoreDatabase';"
  if ($Exists -ne '0') { throw "Generated restore database '$RestoreDatabase' already exists." }

  $RestoreStartedAt = [DateTimeOffset]::UtcNow
  & docker exec $ContainerId createdb -U $DatabaseUser -T template0 $RestoreDatabase
  if ($LASTEXITCODE -ne 0) { throw 'Creating isolated restore database failed.' }
  $CreatedRestore = $true
  & docker exec $ContainerId pg_restore -U $DatabaseUser -d $RestoreDatabase --exit-on-error --no-owner --no-privileges $ContainerBackup
  if ($LASTEXITCODE -ne 0) { throw 'pg_restore failed.' }
  $RestoreCompletedAt = [DateTimeOffset]::UtcNow

  $SourceManifest = Get-DatabaseManifest -Database $SourceDatabase
  $RestoreManifest = Get-DatabaseManifest -Database $RestoreDatabase
  $RowCountMatch = $SourceManifest.total_rows -eq $RestoreManifest.total_rows -and $SourceManifest.table_count -eq $RestoreManifest.table_count
  $FingerprintMatch = $SourceManifest.manifest_sha256 -eq $RestoreManifest.manifest_sha256
  $ObservedRpoSeconds = [math]::Round(($RestoreStartedAt - $BackupStartedAt).TotalSeconds, 3)
  $ObservedRtoSeconds = [math]::Round(($RestoreCompletedAt - $RestoreStartedAt).TotalSeconds, 3)

  $Report = [ordered]@{
    schema_version = 'stage5-postgres-backup-restore-v1'
    status = $(if ($RowCountMatch -and $FingerprintMatch) { 'PASS' } else { 'FAIL' })
    scope = 'local_non_production_isolated_restore'
    started_at = $StartedAt.ToString('o')
    finished_at = ([DateTimeOffset]::UtcNow).ToString('o')
    source_database = $SourceDatabase
    isolated_database = $RestoreDatabase
    isolated_database_retained = [bool]$KeepIsolatedDatabase
    backup = [ordered]@{
      file = $BackupName
      bytes = (Get-Item -LiteralPath $BackupPath).Length
      sha256 = $BackupHash
      format = $Policy.postgres.backup_format
      encrypted = $false
      encryption_status = 'BLOCKED_PRODUCTION_KMS_OR_BACKUP_ENCRYPTION_NOT_CONFIGURED'
    }
    verification = [ordered]@{
      row_count_match = $RowCountMatch
      fingerprint_match = $FingerprintMatch
      source_table_count = $SourceManifest.table_count
      restored_table_count = $RestoreManifest.table_count
      source_total_rows = $SourceManifest.total_rows
      restored_total_rows = $RestoreManifest.total_rows
      source_manifest_sha256 = $SourceManifest.manifest_sha256
      restored_manifest_sha256 = $RestoreManifest.manifest_sha256
    }
    timing = [ordered]@{
      observed_rpo_seconds = $ObservedRpoSeconds
      observed_rto_seconds = $ObservedRtoSeconds
      rpo_target_seconds = $Policy.postgres.rpo_target_seconds
      rto_target_seconds = $Policy.postgres.rto_target_seconds
      rpo_is_local_proxy = $true
      production_rpo_status = 'BLOCKED_NO_PITR_OR_PRODUCTION_BACKUP_SCHEDULE'
      production_rto_status = 'BLOCKED_NO_PRODUCTION_HA_RECOVERY_EXERCISE'
    }
    safety = [ordered]@{
      production = $false
      volume_deleted = $false
      credentials_recorded = $false
    }
  }
  $Report | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath $ReportPath -Encoding utf8
  if ($Report.status -ne 'PASS') { throw "Backup restore verification failed. See $ReportPath" }
  Write-Output "Local isolated backup/restore PASS: $ReportPath"
}
finally {
  & docker exec $ContainerId rm -f $ContainerBackup 2>$null | Out-Null
  if ($CreatedRestore -and -not $KeepIsolatedDatabase) {
    & docker exec $ContainerId dropdb -U $DatabaseUser --if-exists $RestoreDatabase 2>$null | Out-Null
  }
}
