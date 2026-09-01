[CmdletBinding()]
param(
  [Parameter(Mandatory = $true)]
  [ValidatePattern('^[a-zA-Z0-9_]+$')]
  [string]$DatabaseName,

  [string]$ContainerId,

  [string]$DatabaseUser = 'passport',

  [string]$MigrationDirectory,

  [switch]$ConfirmNonProductionTarget
)

$ErrorActionPreference = 'Stop'
$ProjectRoot = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
if (-not $MigrationDirectory) {
  $MigrationDirectory = Join-Path $ProjectRoot 'db\migrations'
}
$MigrationDirectory = (Resolve-Path $MigrationDirectory).Path

if (-not $ConfirmNonProductionTarget) {
  throw 'Refusing migration execution without -ConfirmNonProductionTarget.'
}
if ($DatabaseName -match '(?i)^(passport|postgres|production|prod)$') {
  throw "Refusing production-looking or shared database target '$DatabaseName'."
}

if (-not $ContainerId) {
  $ContainerId = (& docker compose -f (Join-Path $ProjectRoot 'compose.yaml') ps -q postgres).Trim()
}
if (-not $ContainerId) {
  throw 'PostgreSQL container is unavailable.'
}

$Policy = Get-Content -Raw (Join-Path $ProjectRoot 'infra\data\reliability-policy.json') | ConvertFrom-Json
$LockId = [int64]$Policy.postgres.migration_lock.lock_id
$Files = @(Get-ChildItem -LiteralPath $MigrationDirectory -Filter '*.sql' -File | Sort-Object Name)
if ($Files.Count -eq 0) {
  throw 'No migration files were found.'
}

$Builder = [System.Text.StringBuilder]::new()
[void]$Builder.AppendLine('\set ON_ERROR_STOP on')
[void]$Builder.AppendLine("SELECT pg_advisory_lock($LockId);")
foreach ($File in $Files) {
  [void]$Builder.AppendLine("-- migration: $($File.Name)")
  [void]$Builder.AppendLine((Get-Content -Raw -LiteralPath $File.FullName))
}
[void]$Builder.AppendLine("SELECT pg_advisory_unlock($LockId);")

# SQL is sent through stdin so credentials and migration text are not placed in
# process arguments or evidence files. Session close releases the lock on error.
$Builder.ToString() | & docker exec -i $ContainerId psql -X -v ON_ERROR_STOP=1 -U $DatabaseUser -d $DatabaseName | Out-Null
if ($LASTEXITCODE -ne 0) {
  throw 'Locked migration execution failed.'
}

[ordered]@{
  status = 'PASS'
  database = $DatabaseName
  migration_count = $Files.Count
  advisory_lock = $LockId
  production = $false
} | ConvertTo-Json
