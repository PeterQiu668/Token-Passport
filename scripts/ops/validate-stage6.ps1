[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$EvidenceRoot = Join-Path $RepoRoot 'output\go-live\stage-6'
New-Item -ItemType Directory -Path $EvidenceRoot -Force | Out-Null

$checks = [System.Collections.Generic.List[object]]::new()
function Add-Check([string]$Name, [string]$Status, [string]$Detail) {
  $checks.Add([ordered]@{ name = $Name; status = $Status; detail = $Detail })
}

Push-Location $RepoRoot
try {
  $nodeOutput = & node .\tests\operations\stage6-static.test.mjs 2>&1
  if ($LASTEXITCODE -ne 0) {
    throw "Stage 6 static test failed: $($nodeOutput -join [Environment]::NewLine)"
  }
  Add-Check 'stage6_static_contract' 'PASS' (($nodeOutput | Select-Object -Last 1) -join '')

  $parseErrors = $null
  foreach ($script in @(
    '.\scripts\ops\p1-tabletop.ps1',
    '.\scripts\ops\rollback-drill.ps1',
    '.\scripts\ops\validate-stage6.ps1'
  )) {
    [void][System.Management.Automation.Language.Parser]::ParseFile(
      (Resolve-Path $script).Path,
      [ref]$null,
      [ref]$parseErrors
    )
    if ($parseErrors.Count -gt 0) {
      throw "PowerShell AST validation failed for ${script}: $($parseErrors.Message -join '; ')"
    }
  }
  Add-Check 'powershell_ast' 'PASS' 'All Stage 6 operations scripts parse successfully.'

  & .\scripts\ops\p1-tabletop.ps1 | Out-Null
  Add-Check 'p1_tabletop_dry_run' 'PASS' 'Dry-run evidence generated; no notification or production action executed.'

  & .\scripts\ops\rollback-drill.ps1 | Out-Null
  Add-Check 'rollback_dry_run' 'PASS' 'Dry-run evidence generated; production execution is intentionally blocked.'

  $promtool = Get-Command promtool -ErrorAction SilentlyContinue
  if ($promtool) {
    $promConfig = & $promtool.Source check config .\observability\prometheus.yaml 2>&1
    $promConfigExit = $LASTEXITCODE
    $promRules = & $promtool.Source check rules .\observability\prometheus-alerts.yaml 2>&1
    $promRulesExit = $LASTEXITCODE
    if ($promConfigExit -ne 0 -or $promRulesExit -ne 0) {
      throw "promtool rejected Stage 6 configuration: $($promConfig -join ' '); $($promRules -join ' ')"
    }
    Add-Check 'promtool' 'PASS' 'Prometheus configuration and rules passed promtool.'
  } else {
    Add-Check 'promtool' 'BLOCKED' 'promtool is not installed; repository static semantic checks passed.'
  }

  $otelcol = Get-Command otelcol -ErrorAction SilentlyContinue
  if ($otelcol) {
    $otelOutput = & $otelcol.Source validate --config .\observability\otel-collector.yaml 2>&1
    if ($LASTEXITCODE -ne 0) {
      throw "otelcol rejected Stage 6 configuration: $($otelOutput -join ' ')"
    }
    Add-Check 'otelcol_validate' 'PASS' 'OTel Collector configuration passed binary validation.'
  } else {
    Add-Check 'otelcol_validate' 'BLOCKED' 'otelcol is not installed; repository static semantic checks passed.'
  }

  $report = [ordered]@{
    schema_version = 1
    stage = 6
    generated_at_utc = (Get-Date).ToUniversalTime().ToString('o')
    stage_status = 'BLOCKED'
    non_blocked_work = 'PASS'
    ac_086 = [ordered]@{ status = 'BLOCKED'; reason = 'BLOCKED_REAL_END_TO_END_TRACE_AND_PRODUCTION_SCAN' }
    ac_087 = [ordered]@{ status = 'BLOCKED'; reason = 'BLOCKED_REAL_ALERT_DELIVERY' }
    ac_088 = [ordered]@{ status = 'BLOCKED'; reason = 'BLOCKED_REAL_WAF_AND_ABUSE_TEST' }
    ac_089 = [ordered]@{ status = 'BLOCKED'; reason = 'BLOCKED_REAL_PARTICIPANTS_AND_PRODUCTION_ROLLBACK' }
    checks = $checks
    production_actions_executed = $false
    real_domains_or_credentials_included = $false
  }
  $report | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath (Join-Path $EvidenceRoot 'latest.json') -Encoding utf8
  Write-Output ($report | ConvertTo-Json -Depth 8 -Compress)
} finally {
  Pop-Location
}
