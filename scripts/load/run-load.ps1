param(
  [ValidateSet('all','nonstream','sse')]
  [string]$Mode = 'all',
  [switch]$Quick,
  [string]$Duration = '',
  [int]$Workers = 768,
  [string]$GatewayUrl = 'http://127.0.0.1:18080',
  [string]$ControlUrl = 'http://127.0.0.1:18081',
  [string]$OutputDirectory = '',
  [double]$MaxErrorRate = 0.01,
  [int]$NonStreamP95Milliseconds = 2000,
  [int]$SseP95Milliseconds = 5000,
  [double]$MaxMemoryGrowthPercent = 30,
  [double]$MaxGoroutineGrowthPercent = 20,
  [double]$MaxFDGrowthPercent = 20,
  [bool]$RequireDockerMetrics = $true
)

$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
if (-not $OutputDirectory) {
  $OutputDirectory = Join-Path $Root 'output\load'
}
New-Item -ItemType Directory -Path $OutputDirectory -Force | Out-Null

$ProjectGo = Join-Path $Root '.tools\go\bin\go.exe'
if (Test-Path -LiteralPath $ProjectGo) {
  $Go = $ProjectGo
} else {
  $GoCommand = Get-Command go -ErrorAction SilentlyContinue
  if (-not $GoCommand) {
    throw 'Go is required. Install the approved project-local Go runtime under .tools/go or put go on PATH.'
  }
  $Go = $GoCommand.Source
}

try {
  $health = Invoke-RestMethod -Uri "$GatewayUrl/healthz" -Method Get -TimeoutSec 10
  if ($health.status -ne 'ok') { throw 'Gateway health check did not return status=ok.' }
} catch {
  throw "Gateway is not ready at $GatewayUrl. Start the Release 0 stack before load testing. $($_.Exception.Message)"
}

function Invoke-LoadProfile {
  param([string]$Profile, [int]$P95Milliseconds)

  $Stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
  $Report = Join-Path $OutputDirectory "$Profile-$Stamp.json"
  $Arguments = @(
    'run', '.\tests\load\cmd\loadgen',
    '-mode', $Profile,
    '-gateway-url', $GatewayUrl,
    '-control-url', $ControlUrl,
    '-output', $Report,
    '-max-error-rate', ([string]::Format([Globalization.CultureInfo]::InvariantCulture, '{0}', $MaxErrorRate)),
    '-max-p95-ms', $P95Milliseconds,
    '-workers', $Workers,
    '-max-memory-growth-percent', ([string]::Format([Globalization.CultureInfo]::InvariantCulture, '{0}', $MaxMemoryGrowthPercent)),
    '-max-goroutine-growth-percent', ([string]::Format([Globalization.CultureInfo]::InvariantCulture, '{0}', $MaxGoroutineGrowthPercent)),
    '-max-fd-growth-percent', ([string]::Format([Globalization.CultureInfo]::InvariantCulture, '{0}', $MaxFDGrowthPercent)),
    "-require-docker-metrics=$($RequireDockerMetrics.ToString().ToLowerInvariant())"
  )
  if ($Quick) { $Arguments += '-quick' }
  if ($Duration) { $Arguments += @('-duration', $Duration) }

  Write-Host "Running $Profile load profile; report=$Report"
  Push-Location $Root
  try {
    & $Go @Arguments | ForEach-Object { Write-Host $_ }
    if ($LASTEXITCODE -ne 0) {
      throw "$Profile load profile failed with exit code $LASTEXITCODE. See $Report"
    }
  } finally {
    Pop-Location
  }
  Write-Output $Report
}

function Start-TestQuotaLease {
  if ($Quick) { return $null }
  if (-not $env:TP_INTERNAL_SERVICE_TOKEN) {
    $EnvFile = Join-Path $Root '.env'
    $Line = Get-Content -LiteralPath $EnvFile | Where-Object { $_ -match '^TP_INTERNAL_SERVICE_TOKEN=' } | Select-Object -First 1
    if (-not $Line) { throw 'Formal load requires TP_INTERNAL_SERVICE_TOKEN in the process environment or project .env.' }
    $env:TP_INTERNAL_SERVICE_TOKEN = $Line.Substring($Line.IndexOf('=') + 1).Trim()
  }
  $Session = Invoke-RestMethod -Uri "$ControlUrl/api/auth/session" -Method Post -ContentType 'application/json' -Body '{"role":"owner"}' -TimeoutSec 10
  $Headers = @{
    'X-Internal-Service-Token' = $env:TP_INTERNAL_SERVICE_TOKEN
    'X-Token-Passport-Tenant-ID' = $Session.identity.tenant_id
    'X-Token-Passport-User-ID' = $Session.identity.user_id
  }
  $Routes = Invoke-RestMethod -Uri "$ControlUrl/internal/v1/routes/candidates" -Method Get -Headers $Headers -TimeoutSec 10
  $Candidate = $Routes.data | Where-Object { $_.provider_id -eq 'mock-free' -and $_.quota.dimension -eq 'tokens' } | Select-Object -First 1
  if (-not $Candidate) { throw 'Formal load could not find the owner-scoped mock-free token route.' }
  $OriginalRemaining = [int64]$Candidate.quota.remaining
  $LoadRemaining = [int64]1000000000000
  $Body = @{
    tenant_id = $Session.identity.tenant_id
    user_id = $Session.identity.user_id
    snapshot = @{
      connection_id = $Candidate.connection_id
      quota_type = 'always_free'
      dimension = 'tokens'
      remaining = $LoadRemaining
      limit_value = $LoadRemaining
      reserved = 0
      confidence = 'measured'
      source_url = 'mock://formal-load-lease'
    }
  } | ConvertTo-Json -Depth 5
  Invoke-RestMethod -Uri "$ControlUrl/internal/v1/quota-snapshots" -Method Post -Headers $Headers -ContentType 'application/json' -Body $Body -TimeoutSec 10 | Out-Null
  return [ordered]@{ Headers=$Headers; TenantID=$Session.identity.tenant_id; UserID=$Session.identity.user_id; ConnectionID=$Candidate.connection_id; OriginalRemaining=$OriginalRemaining }
}

function Stop-TestQuotaLease($Lease) {
  if (-not $Lease) { return }
  $Body = @{
    tenant_id = $Lease.TenantID
    user_id = $Lease.UserID
    snapshot = @{
      connection_id = $Lease.ConnectionID
      quota_type = 'always_free'
      dimension = 'tokens'
      remaining = [int64]$Lease.OriginalRemaining
      limit_value = [int64]$Lease.OriginalRemaining
      reserved = 0
      confidence = 'measured'
      source_url = 'mock://release0-restored-after-load'
    }
  } | ConvertTo-Json -Depth 5
  Invoke-RestMethod -Uri "$ControlUrl/internal/v1/quota-snapshots" -Method Post -Headers $Lease.Headers -ContentType 'application/json' -Body $Body -TimeoutSec 15 | Out-Null
}

$Reports = @()
$QuotaLease = Start-TestQuotaLease
try {
  if ($Mode -eq 'all' -or $Mode -eq 'nonstream') {
    $Reports += Invoke-LoadProfile -Profile 'nonstream' -P95Milliseconds $NonStreamP95Milliseconds
  }
  if ($Mode -eq 'all' -or $Mode -eq 'sse') {
    $Reports += Invoke-LoadProfile -Profile 'sse' -P95Milliseconds $SseP95Milliseconds
  }
} finally {
  Stop-TestQuotaLease $QuotaLease
}

Write-Output "Load gate passed. Reports:"
$Reports | ForEach-Object { Write-Output "  $_" }
