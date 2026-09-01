[CmdletBinding()]
param(
  [string]$ContainerId,
  [string]$OutputDirectory
)

$ErrorActionPreference = 'Stop'
$ProjectRoot = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$StageDirectory = Join-Path $ProjectRoot 'output\go-live\stage-5'
if (-not $OutputDirectory) { $OutputDirectory = $StageDirectory }
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$Stamp = [DateTimeOffset]::UtcNow.ToString('yyyyMMdd-HHmmss')
$ReportPath = Join-Path $OutputDirectory "redis-reliability-$Stamp.json"

if (-not $ContainerId) {
  $ContainerId = (& docker compose -f (Join-Path $ProjectRoot 'compose.yaml') ps -q redis).Trim()
}
if (-not $ContainerId) { throw 'Redis container is unavailable.' }

function Get-RedisConfigValue {
  param([string]$Name)
  $Result = @(& docker exec $ContainerId redis-cli --raw CONFIG GET $Name)
  if ($LASTEXITCODE -ne 0 -or $Result.Count -lt 2) { throw "Unable to read Redis config '$Name'." }
  return [string]$Result[-1]
}

$AppendOnly = Get-RedisConfigValue 'appendonly'
$AppendFsync = Get-RedisConfigValue 'appendfsync'
$Save = Get-RedisConfigValue 'save'
$GoCommand = Get-Command go -ErrorAction SilentlyContinue
if ($GoCommand) {
  $GoExecutable = $GoCommand.Source
}
else {
  $GoExecutable = Join-Path $ProjectRoot '.tools\go\bin\go.exe'
  if (-not (Test-Path -LiteralPath $GoExecutable)) {
    throw 'Go is unavailable in PATH and the project portable Go executable was not found.'
  }
}

$PreviousGoCache = $env:GOCACHE
try {
  $env:GOCACHE = Join-Path $env:TEMP 'token-passport-stage5-gocache'
  $TestOutput = & $GoExecutable test ./services/gateway/internal/gateway -run 'TestAdmissionBackendFailureFailsClosedBeforeRoute|TestStage2RedisFailureFailsClosedIntegration' -count=1 2>&1
  $GoExit = $LASTEXITCODE
}
finally {
  $env:GOCACHE = $PreviousGoCache
}

$AofPass = $AppendOnly -eq 'yes' -and $AppendFsync -eq 'everysec'
$FailClosedPass = $GoExit -eq 0
$Report = [ordered]@{
  schema_version = 'stage5-redis-reliability-v1'
  status = $(if ($AofPass -and $FailClosedPass) { 'PASS' } else { 'FAIL' })
  scope = 'local_single_node_configuration_and_fail_closed_regression'
  checked_at = [DateTimeOffset]::UtcNow.ToString('o')
  aof = [ordered]@{
    appendonly = $AppendOnly
    appendfsync = $AppendFsync
    save_policy_present = -not [string]::IsNullOrWhiteSpace($Save)
    passed = $AofPass
  }
  fail_closed = [ordered]@{
    regression_exit_code = $GoExit
    tests = @('TestAdmissionBackendFailureFailsClosedBeforeRoute','TestStage2RedisFailureFailsClosedIntegration')
    passed = $FailClosedPass
    upstream_dispatch_must_remain_zero = $true
  }
  ha = [ordered]@{
    status = 'BLOCKED_SINGLE_NODE_LOCAL_REDIS'
    automatic_failover_tested = $false
    ledger_reconciliation_tested = $false
  }
  safety = [ordered]@{
    credentials_recorded = $false
    redis_values_read = $false
    volume_deleted = $false
  }
}
$Report | ConvertTo-Json -Depth 7 | Set-Content -LiteralPath $ReportPath -Encoding utf8
if ($Report.status -ne 'PASS') {
  $TestOutput | Select-Object -Last 20
  throw "Redis reliability check failed. See $ReportPath"
}
Write-Output "Local Redis durability/fail-closed PASS: $ReportPath"
