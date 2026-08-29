param(
  [string]$ControlUrl = 'http://127.0.0.1:18081',
  [int]$Workers = 200,
  [int64]$Amount = 10,
  [int64]$Limit = 1000,
  [string]$OutputPath = ''
)

$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
if (-not $OutputPath) {
  $OutputPath = Join-Path $Root ("output\quota\quota-race-{0}.json" -f (Get-Date -Format 'yyyyMMdd-HHmmss'))
}
if (-not $env:TP_INTERNAL_SERVICE_TOKEN) {
  $EnvFile = Join-Path $Root '.env'
  $Line = Get-Content -LiteralPath $EnvFile | Where-Object { $_ -match '^TP_INTERNAL_SERVICE_TOKEN=' } | Select-Object -First 1
  if (-not $Line) { throw 'TP_INTERNAL_SERVICE_TOKEN is required in the process environment or project .env.' }
  $env:TP_INTERNAL_SERVICE_TOKEN = $Line.Substring($Line.IndexOf('=') + 1).Trim()
}
$Go = Join-Path $Root '.tools\go\bin\go.exe'
if (-not (Test-Path -LiteralPath $Go)) { $Go = (Get-Command go -ErrorAction Stop).Source }
Push-Location $Root
try {
  & $Go run .\tests\load\cmd\quota-race -control-url $ControlUrl -workers $Workers -amount $Amount -limit $Limit -output $OutputPath
  if ($LASTEXITCODE -ne 0) { throw "Atomic quota race failed. See $OutputPath" }
} finally {
  Pop-Location
}
Write-Output "Atomic quota race passed. Report: $OutputPath"
