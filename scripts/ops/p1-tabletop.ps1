[CmdletBinding()]
param(
  [ValidateSet('telemetry-exposure', 'cross-tenant-denial', 'redis-fail-closed')]
  [string]$Scenario = 'telemetry-exposure',
  [string]$OutputPath
)

$ErrorActionPreference = 'Stop'
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$EvidenceRoot = Join-Path $RepoRoot 'output\go-live\stage-6'
if (-not $OutputPath) {
  $OutputPath = Join-Path $EvidenceRoot 'p1-tabletop-dry-run.json'
}

New-Item -ItemType Directory -Path $EvidenceRoot -Force | Out-Null
$resolvedParent = (Resolve-Path (Split-Path -Parent $OutputPath)).Path
if (-not $resolvedParent.StartsWith($EvidenceRoot, [StringComparison]::OrdinalIgnoreCase)) {
  throw 'OutputPath must remain under output/go-live/stage-6.'
}

$steps = @(
  @{ minute = 0; owner = 'incident_commander'; action = 'declare P1 and freeze unrelated changes'; evidence = 'incident timeline entry' },
  @{ minute = 5; owner = 'operations_lead'; action = 'select narrow reversible containment'; evidence = 'approved containment decision' },
  @{ minute = 8; owner = 'security_lead'; action = 'bound exposure and begin evidence custody'; evidence = 'sanitized custody record' },
  @{ minute = 10; owner = 'communications_lead'; action = 'prepare first internal update'; evidence = 'message draft without customer content' },
  @{ minute = 15; owner = 'incident_commander'; action = 'review containment and next update'; evidence = 'decision and next checkpoint' },
  @{ minute = 30; owner = 'scribe'; action = 'record recovery criteria and review owners'; evidence = 'exercise closeout' }
)

$report = [ordered]@{
  schema_version = 1
  exercise = 'p1-tabletop'
  mode = 'dry-run'
  scenario = $Scenario
  generated_at_utc = (Get-Date).ToUniversalTime().ToString('o')
  dry_run_status = 'PASS'
  ac_089 = 'BLOCKED'
  production_actions_executed = $false
  notification_delivered = $false
  roles = @('incident_commander', 'operations_lead', 'security_lead', 'communications_lead', 'scribe')
  steps = $steps
  blockers = @(
    'BLOCKED_REAL_ONCALL_PARTICIPANTS',
    'BLOCKED_REAL_ALERT_DELIVERY',
    'BLOCKED_PRODUCTION_ROLLBACK'
  )
  runbooks = @(
    'observability/runbooks/INCIDENT_RESPONSE.md',
    'observability/runbooks/COMMUNICATIONS.md',
    'observability/runbooks/EVIDENCE_PRESERVATION.md'
  )
}

$report | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath $OutputPath -Encoding utf8
Write-Output "P1 tabletop dry-run PASS: $OutputPath"
