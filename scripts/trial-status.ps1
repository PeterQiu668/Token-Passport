param(
  [string]$WebUrl = 'http://127.0.0.1:13000',
  [string]$GatewayUrl = 'http://127.0.0.1:18080',
  [string]$ControlUrl = 'http://127.0.0.1:18081'
)

$ErrorActionPreference = 'Stop'
$Root = Resolve-Path (Join-Path $PSScriptRoot '..')
$ExpectedServices = @(
  'postgres',
  'redis',
  'control-api',
  'mock-provider',
  'transport-adapter',
  'policy',
  'gateway',
  'web'
)

Push-Location $Root
try {
  docker version --format 'Docker Engine {{.Server.Version}}' | Out-Null
  if ($LASTEXITCODE -ne 0) { throw 'Docker Engine is unavailable.' }

  $RunningServices = @(docker compose ps --services --status running)
  if ($LASTEXITCODE -ne 0) { throw 'Could not inspect the Compose stack.' }
  $Missing = @($ExpectedServices | Where-Object { $_ -notin $RunningServices })
  if ($Missing.Count -gt 0) {
    throw "Trial stack is incomplete. Missing: $($Missing -join ', ')"
  }

  $Gateway = Invoke-RestMethod -Uri "$GatewayUrl/healthz" -TimeoutSec 5
  $Control = Invoke-RestMethod -Uri "$ControlUrl/healthz" -TimeoutSec 5
  $Web = Invoke-RestMethod -Uri "$WebUrl/auth/session" -TimeoutSec 5
  if ($Gateway.status -ne 'ok' -or $Control.status -ne 'ok') {
    throw 'Gateway or Control health check did not return ok.'
  }
  if (-not $Web.configured) { throw 'Web has no invited trial account configured.' }

  [pscustomobject]@{
    status = 'ready'
    services = $RunningServices.Count
    gateway = $Gateway.status
    control = $Control.status
    control_store = $Control.store
    web_configured = [bool]$Web.configured
    web_url = $WebUrl
    checked_at = (Get-Date).ToUniversalTime().ToString('o')
  } | Format-List
}
finally {
  Pop-Location
}
