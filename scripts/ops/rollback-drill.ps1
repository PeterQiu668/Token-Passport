[CmdletBinding()]
param(
  [ValidateSet('DryRun', 'Execute')]
  [string]$Mode = 'DryRun',
  [string]$ChangeId = 'CHANGE-DRY-RUN',
  [string]$CurrentDigest = ('sha256:' + ('a' * 64)),
  [string]$TargetDigest = ('sha256:' + ('b' * 64)),
  [string]$OutputPath
)

$ErrorActionPreference = 'Stop'
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$EvidenceRoot = Join-Path $RepoRoot 'output\go-live\stage-6'
if (-not $OutputPath) {
  $OutputPath = Join-Path $EvidenceRoot 'rollback-dry-run.json'
}

if ($Mode -eq 'Execute') {
  throw 'BLOCKED_PRODUCTION_ROLLBACK: this repository script is intentionally dry-run only.'
}
if ($CurrentDigest -notmatch '^sha256:[a-f0-9]{64}$' -or $TargetDigest -notmatch '^sha256:[a-f0-9]{64}$') {
  throw 'Image digests must be immutable sha256 values.'
}
if ($CurrentDigest -eq $TargetDigest) {
  throw 'CurrentDigest and TargetDigest must differ.'
}

New-Item -ItemType Directory -Path $EvidenceRoot -Force | Out-Null
$resolvedParent = (Resolve-Path (Split-Path -Parent $OutputPath)).Path
if (-not $resolvedParent.StartsWith($EvidenceRoot, [StringComparison]::OrdinalIgnoreCase)) {
  throw 'OutputPath must remain under output/go-live/stage-6.'
}

$report = [ordered]@{
  schema_version = 1
  exercise = 'rollback'
  mode = 'dry-run'
  change_id = $ChangeId
  generated_at_utc = (Get-Date).ToUniversalTime().ToString('o')
  dry_run_status = 'PASS'
  ac_089 = 'BLOCKED'
  production_actions_executed = $false
  current_digest = $CurrentDigest
  target_digest = $TargetDigest
  preconditions = @(
    'named incident or change and approver',
    'target is last approved immutable release',
    'schema is backward compatible or forward-fix is approved',
    'baseline metrics and ledger state captured',
    'abort threshold and restore-forward owner recorded'
  )
  planned_steps = @(
    'freeze unrelated changes',
    'shift a bounded traffic slice using the approved deployment system',
    'verify health, tenant isolation, admission, receipts and SSE',
    'increase traffic only while safety thresholds remain acceptable',
    'preserve deployment events, metrics and approvals',
    'record final traffic state and incident commander decision'
  )
  abort_conditions = @(
    'cross-tenant or credential isolation signal',
    'quota mismatch or unintended paid dispatch',
    'error rate or latency exceeds approved threshold',
    'receipt, session or SSE consistency regression'
  )
  blockers = @('BLOCKED_APPROVED_PRODUCTION_ENVIRONMENT', 'BLOCKED_PRODUCTION_ROLLBACK')
  runbook = 'observability/runbooks/ROLLBACK.md'
}

$report | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath $OutputPath -Encoding utf8
Write-Output "Rollback dry-run PASS: $OutputPath"
