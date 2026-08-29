param(
  [string]$GatewayUrl = 'http://127.0.0.1:18080',
  [string]$ControlUrl = 'http://127.0.0.1:18081',
  [string]$OutputPath = ''
)

$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
if (-not $OutputPath) {
  $Directory = Join-Path $Root 'output\faults'
  New-Item -ItemType Directory -Path $Directory -Force | Out-Null
  $OutputPath = Join-Path $Directory ("redis-failclosed-{0}.json" -f (Get-Date -Format 'yyyyMMdd-HHmmss'))
}
$Report = [ordered]@{ schema_version='release0-redis-failclosed-v1'; started_at=(Get-Date).ToUniversalTime().ToString('o'); response_status=0; mock_rx_bytes_before=0; mock_rx_bytes_after=0; upstream_bytes_delta=0; control_recovered=$false; passed=$false; finished_at=$null }
$Paused = $false
$Relay = $null
$Session = $null
try {
  $Session = Invoke-RestMethod -Uri "$ControlUrl/api/auth/session" -Method Post -ContentType 'application/json' -Body '{"role":"owner"}' -TimeoutSec 10
  $Headers = @{ Authorization = "Bearer $($Session.token)" }
  $Relay = Invoke-RestMethod -Uri "$ControlUrl/api/relay-keys" -Headers $Headers -Method Post -ContentType 'application/json' -Body '{"name":"redis-failclosed"}' -TimeoutSec 10
  $MockID = (& docker compose -f (Join-Path $Root 'compose.yaml') ps -q mock-provider).Trim()
  if (-not $MockID) { throw 'Mock provider container is unavailable.' }
  $Before = [int64]((& docker exec $MockID cat /sys/class/net/eth0/statistics/rx_bytes).Trim())
  $Report.mock_rx_bytes_before = $Before
  & docker compose -f (Join-Path $Root 'compose.yaml') pause redis | Out-Null
  if ($LASTEXITCODE -ne 0) { throw 'Failed to pause Redis.' }
  $Paused = $true
  try {
    Invoke-WebRequest -UseBasicParsing -Uri "$GatewayUrl/v1/responses" -Headers @{ Authorization = "Bearer $($Relay.secret)" } -Method Post -ContentType 'application/json' -Body '{"model":"smart-auto","input":"redis fail closed","stream":false}' -TimeoutSec 20 | Out-Null
    $Report.response_status = 200
  } catch {
    if ($_.Exception.Response) { $Report.response_status = [int]$_.Exception.Response.StatusCode }
  }
  $After = [int64]((& docker exec $MockID cat /sys/class/net/eth0/statistics/rx_bytes).Trim())
  $Report.mock_rx_bytes_after = $After
  $Report.upstream_bytes_delta = $After - $Before
} finally {
  if ($Paused) { & docker compose -f (Join-Path $Root 'compose.yaml') unpause redis | Out-Null }
  Start-Sleep -Seconds 2
  try { $Report.control_recovered = ((Invoke-RestMethod -Uri "$ControlUrl/healthz" -TimeoutSec 10).status -eq 'ok') } catch { }
  if ($Relay -and $Session) {
    try { Invoke-WebRequest -UseBasicParsing -Uri "$ControlUrl/api/relay-keys/$($Relay.relay_key.id)" -Headers @{ Authorization = "Bearer $($Session.token)" } -Method Delete -TimeoutSec 10 | Out-Null } catch { }
  }
  $Report.passed = ($Report.response_status -ge 400 -and $Report.upstream_bytes_delta -eq 0 -and $Report.control_recovered)
  $Report.finished_at = (Get-Date).ToUniversalTime().ToString('o')
  $Report | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath $OutputPath -Encoding UTF8
}
if (-not $Report.passed) { throw "Redis fail-closed gate failed. See $OutputPath" }
Write-Output "Redis fail-closed gate passed. Report: $OutputPath"
