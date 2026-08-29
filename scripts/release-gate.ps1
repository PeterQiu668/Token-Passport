param(
  [switch]$Quick,
  [switch]$SkipStackStart,
  [switch]$SkipLoad,
  [switch]$SkipRestart,
  [switch]$SkipSupplyChain,
  [string]$GatewayUrl = 'http://127.0.0.1:18080',
  [string]$ControlUrl = 'http://127.0.0.1:18081',
  [string]$TransportUrl = 'http://127.0.0.1:18083',
  [string]$OutputPath = ''
)

$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
if (-not $OutputPath) {
  $Directory = Join-Path $Root 'output\release-gate'
  New-Item -ItemType Directory -Path $Directory -Force | Out-Null
  $Profile = if ($Quick) { 'quick' } else { 'full' }
  $OutputPath = Join-Path $Directory ("release0-$Profile-{0}.json" -f (Get-Date -Format 'yyyyMMdd-HHmmss'))
} else {
  New-Item -ItemType Directory -Path (Split-Path -Parent $OutputPath) -Force | Out-Null
}

$ProjectGo = Join-Path $Root '.tools\go\bin\go.exe'
if (Test-Path -LiteralPath $ProjectGo) { $Go = $ProjectGo } else {
  $GoCommand = Get-Command go -ErrorAction SilentlyContinue
  $Go = if ($GoCommand) { $GoCommand.Source } else { $null }
}
$OriginalProcessPath = $env:PATH
if ($Go) { $env:PATH = "$(Split-Path -Parent $Go);$env:PATH" }

$Report = [ordered]@{
  schema_version = 'release0-gate-v1'
  profile = if ($Quick) { 'quick-preflight' } else { 'release0-full' }
  started_at = (Get-Date).ToUniversalTime().ToString('o')
  finished_at = $null
  stages = @()
  passed = $false
  failed_stages = @()
}

function Invoke-GateStage {
  param([string]$Name, [scriptblock]$Action, [bool]$Required = $true)
  $Started = Get-Date
  $Output = @()
  $Passed = $false
  $ErrorMessage = $null
  Write-Host "`n==> $Name"
  try {
    $Output = @(& $Action 2>&1 | Tee-Object -Variable Captured)
    $Passed = $true
  } catch {
    $ErrorMessage = $_.Exception.Message
    Write-Host "FAILED: $ErrorMessage" -ForegroundColor Red
  }
  $Finished = Get-Date
  $Text = (($Output | ForEach-Object { [string]$_ }) -join "`n")
  if ($Text.Length -gt 8000) { $Text = $Text.Substring($Text.Length - 8000) }
  $Stage = [ordered]@{
    name=$Name
    required=$Required
    passed=$Passed
    started_at=$Started.ToUniversalTime().ToString('o')
    duration_seconds=[Math]::Round(($Finished-$Started).TotalSeconds, 3)
    output_tail=$Text
    error=$ErrorMessage
  }
  $script:Report.stages += $Stage
  if ($Required -and -not $Passed) { $script:Report.failed_stages += $Name }
}

function Assert-Native([string]$Name) {
  if ($LASTEXITCODE -ne 0) { throw "$Name failed with exit code $LASTEXITCODE" }
}

function Wait-StackHealth {
  $Deadline = (Get-Date).AddMinutes(3)
  do {
    try {
      $Gateway = Invoke-RestMethod -Uri "$GatewayUrl/healthz" -Method Get -TimeoutSec 5
      $Control = Invoke-RestMethod -Uri "$ControlUrl/healthz" -Method Get -TimeoutSec 5
      if ($Gateway.status -eq 'ok' -and $Control.status -eq 'ok') { return 'Gateway and control API are healthy.' }
    } catch { }
    Start-Sleep -Seconds 2
  } while ((Get-Date) -lt $Deadline)
  throw 'Release 0 stack did not become healthy within three minutes.'
}

Push-Location $Root
try {
  Invoke-GateStage 'toolchain' {
    if (-not $Go) { throw 'Go is missing. Install the approved project-local Go runtime under .tools/go.' }
    & $Go version; Assert-Native 'go version'
    & node --version; Assert-Native 'node --version'
    & docker version --format '{{.Server.Version}}'; Assert-Native 'docker version'
  }

  Invoke-GateStage 'contracts' {
    & node .\scripts\validate-contracts.mjs; Assert-Native 'contract validation'
    & node .\tests\contracts\run-go-overlay.mjs; Assert-Native 'protocol overlay tests'
  }

  Invoke-GateStage 'go-test' {
    & $Go test .\...; Assert-Native 'go test ./...'
  }

  Invoke-GateStage 'go-vet' {
    & $Go vet .\...; Assert-Native 'go vet ./...'
  }

  Invoke-GateStage 'registry' {
    & node .\scripts\registry\validate-registry.mjs; Assert-Native 'registry validation'
    & node .\scripts\registry\test-registry.mjs; Assert-Native 'registry smoke'
  }

  Invoke-GateStage 'web-smoke' {
    Push-Location .\apps\web
    try { & node .\scripts\smoke.mjs; Assert-Native 'web smoke' } finally { Pop-Location }
  }

  Invoke-GateStage 'secret-scan' {
    & .\scripts\secret-scan.ps1
  }

  Invoke-GateStage 'compose-config' {
    & docker compose config --quiet; Assert-Native 'docker compose config'
  }

  if (-not $SkipStackStart) {
    Invoke-GateStage 'stack-up' {
      & docker compose up --build -d; Assert-Native 'docker compose up'
      Wait-StackHealth
    }
  } else {
    Invoke-GateStage 'stack-health' { Wait-StackHealth }
  }

  Invoke-GateStage 'smoke-and-protocol-e2e' {
    & .\scripts\smoke.ps1 -GatewayUrl $GatewayUrl -ControlUrl $ControlUrl
    & .\scripts\e2e-release0.ps1 -GatewayUrl $GatewayUrl -ControlUrl $ControlUrl
  }

  Invoke-GateStage 'security-live-and-source' {
    $PreviousControl = $env:SECURITY_CONTROL_API_URL
    $PreviousTransport = $env:SECURITY_TRANSPORT_URL
    $PreviousInternal = $env:SECURITY_INTERNAL_TOKEN
    try {
      $env:SECURITY_CONTROL_API_URL = $ControlUrl
      $env:SECURITY_TRANSPORT_URL = $TransportUrl
      $InternalLine = Get-Content -LiteralPath .\.env | Where-Object { $_ -match '^TP_INTERNAL_SERVICE_TOKEN=' } | Select-Object -First 1
      if (-not $InternalLine) { throw 'TP_INTERNAL_SERVICE_TOKEN is missing from .env.' }
      $env:SECURITY_INTERNAL_TOKEN = ($InternalLine -split '=', 2)[1]
      & node .\scripts\security\run-security-qa.mjs; Assert-Native 'security QA'
    } finally {
      $env:SECURITY_CONTROL_API_URL = $PreviousControl
      $env:SECURITY_TRANSPORT_URL = $PreviousTransport
      $env:SECURITY_INTERNAL_TOKEN = $PreviousInternal
    }
  }

  if (-not $SkipRestart) {
    Invoke-GateStage 'restart-consistency' {
      & .\scripts\restart-acceptance.ps1 -GatewayUrl $GatewayUrl -ControlUrl $ControlUrl
    }
  }

  if (-not $SkipLoad) {
    Invoke-GateStage 'load-and-soak' {
      if ($Quick) {
        & .\scripts\load\run-load.ps1 -Quick -GatewayUrl $GatewayUrl -ControlUrl $ControlUrl
      } else {
        & .\scripts\load\run-load.ps1 -GatewayUrl $GatewayUrl -ControlUrl $ControlUrl
      }
    }
  }

  if (-not $SkipSupplyChain) {
    Invoke-GateStage 'sbom' { & .\scripts\sbom.ps1 }
    Invoke-GateStage 'license-policy' { & .\scripts\license-report.ps1 }
  }
} finally {
  Pop-Location
  $env:PATH = $OriginalProcessPath
  $Report.finished_at = (Get-Date).ToUniversalTime().ToString('o')
  $Report.failed_stages = @($Report.failed_stages | Sort-Object -Unique)
  $Report.passed = ($Report.failed_stages.Count -eq 0)
  $Report | ConvertTo-Json -Depth 12 | Set-Content -LiteralPath $OutputPath -Encoding UTF8
}

if (-not $Report.passed) {
  throw "Release 0 gate failed: $($Report.failed_stages -join ', '). Report: $OutputPath"
}
Write-Output "Release 0 gate passed. Report: $OutputPath"
