param(
  [string]$GatewayUrl = 'http://127.0.0.1:18080',
  [string]$ControlUrl = 'http://127.0.0.1:18081',
  [string]$DockerProject = 'token-passport',
  [string[]]$Services = @('postgres','redis','mock-provider','control-api','policy','transport-adapter','gateway'),
  [int]$ReadyTimeoutSeconds = 180,
  [string]$OutputPath = ''
)

$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
if (-not $OutputPath) {
  $Directory = Join-Path $Root 'output\restart'
  New-Item -ItemType Directory -Path $Directory -Force | Out-Null
  $OutputPath = Join-Path $Directory ("restart-consistency-{0}.json" -f (Get-Date -Format 'yyyyMMdd-HHmmss'))
} else {
  New-Item -ItemType Directory -Path (Split-Path -Parent $OutputPath) -Force | Out-Null
}

$Report = [ordered]@{
  schema_version = 'release0-restart-v1'
  started_at = (Get-Date).ToUniversalTime().ToString('o')
  docker_project = $DockerProject
  services = $Services
  container_ids = @{}
  pre_restart_request_id = $null
  checks = @()
  violations = @()
  passed = $false
  finished_at = $null
}
$Relay = $null
$CleanupSessionToken = $null

function Add-Check([string]$Name, [bool]$Passed, [string]$Detail) {
  $script:Report.checks += [ordered]@{ name = $Name; passed = $Passed; detail = $Detail }
  if (-not $Passed) { $script:Report.violations += "$Name`: $Detail" }
}

function Get-Containers {
  $IDs = @(& docker ps -a --filter "label=com.docker.compose.project=$DockerProject" --format '{{.ID}}')
  if ($LASTEXITCODE -ne 0) { throw 'docker ps failed while discovering Release 0 containers.' }
  $Found = @{}
  foreach ($ID in $IDs) {
    $Inspection = @(& docker inspect $ID | ConvertFrom-Json)
    if ($LASTEXITCODE -ne 0 -or $Inspection.Count -ne 1) { throw "docker inspect failed for container: $ID" }
    $Service = $Inspection[0].Config.Labels.'com.docker.compose.service'
    if ($Service) { $Found[$Service] = $ID }
  }
  $Result = @{}
  foreach ($Service in $Services) {
    if (-not $Found.ContainsKey($Service)) { throw "Required container is missing: $Service" }
    $Result[$Service] = $Found[$Service]
  }
  return $Result
}

function Wait-HttpHealth([string]$Name, [string]$Url, [datetime]$Deadline) {
  do {
    try {
      $Health = Invoke-RestMethod -Uri $Url -Method Get -TimeoutSec 5
      if ($Health.status -eq 'ok') {
        Add-Check "$Name HTTP health" $true "$Url returned status=ok"
        return
      }
    } catch { }
    Start-Sleep -Seconds 2
  } while ((Get-Date) -lt $Deadline)
  Add-Check "$Name HTTP health" $false "$Url was not healthy within $ReadyTimeoutSeconds seconds"
  throw "$Name did not become healthy."
}

function Save-Report {
  $Report.finished_at = (Get-Date).ToUniversalTime().ToString('o')
  $Report.passed = ($Report.violations.Count -eq 0)
  $Report | ConvertTo-Json -Depth 10 | Set-Content -LiteralPath $OutputPath -Encoding UTF8
}

try {
  $Containers = Get-Containers
  foreach ($Service in $Services) {
    $Report.container_ids[$Service] = $Containers[$Service].Substring(0, [Math]::Min(12, $Containers[$Service].Length))
  }
  Add-Check 'container discovery' $true "Found all $($Services.Count) required services"

  $Session = Invoke-RestMethod -Uri "$ControlUrl/api/auth/session" -Method Post -ContentType 'application/json' -Body '{"role":"owner"}' -TimeoutSec 10
  $SessionHeaders = @{ Authorization = "Bearer $($Session.token)" }
  $Relay = Invoke-RestMethod -Uri "$ControlUrl/api/relay-keys" -Headers $SessionHeaders -Method Post -ContentType 'application/json' -Body '{"name":"restart-consistency"}' -TimeoutSec 10
  $RelayHeaders = @{ Authorization = "Bearer $($Relay.secret)" }
  Add-Check 'temporary Relay Key' ([bool]$Relay.relay_key.id) 'Created a one-time test key without writing its secret to the report'

  $Body = @{ model='smart-auto'; input='restart consistency before'; stream=$false } | ConvertTo-Json
  $Before = Invoke-RestMethod -Uri "$GatewayUrl/v1/responses" -Headers $RelayHeaders -Method Post -ContentType 'application/json' -Body $Body -TimeoutSec 30
  if (-not $Before.id) { throw 'Pre-restart request did not return an id.' }
  $Report.pre_restart_request_id = $Before.id
  $BeforeReceipt = Invoke-RestMethod -Uri "$ControlUrl/api/receipts/$($Before.id)" -Headers $SessionHeaders -Method Get -TimeoutSec 10
  Add-Check 'pre-restart receipt' ($BeforeReceipt.status -eq 'succeeded' -and [int64]$BeforeReceipt.cost_microunits -eq 0) "receipt=$($BeforeReceipt.status), cost=$($BeforeReceipt.cost_microunits)"

  $IDs = @($Services | ForEach-Object { $Containers[$_] })
  & docker restart @IDs | Out-Null
  if ($LASTEXITCODE -ne 0) { throw 'docker restart failed.' }
  Add-Check 'container restart command' $true "Restarted $($IDs.Count) containers"

  $Deadline = (Get-Date).AddSeconds($ReadyTimeoutSeconds)
  Wait-HttpHealth 'control-api' "$ControlUrl/healthz" $Deadline
  Wait-HttpHealth 'gateway' "$GatewayUrl/healthz" $Deadline

  $AfterSession = Invoke-RestMethod -Uri "$ControlUrl/api/auth/session" -Method Post -ContentType 'application/json' -Body '{"role":"owner"}' -TimeoutSec 10
  $CleanupSessionToken = $AfterSession.token
  $AfterSessionHeaders = @{ Authorization = "Bearer $($AfterSession.token)" }

  try {
    $Models = Invoke-RestMethod -Uri "$GatewayUrl/v1/models" -Headers $RelayHeaders -Method Get -TimeoutSec 20
    Add-Check 'Relay Key survives restart' ($Models.data.Count -gt 0) "Original Relay Key authenticated after restart; models=$($Models.data.Count)"
  } catch {
    Add-Check 'Relay Key survives restart' $false $_.Exception.Message
  }

  try {
    $AfterReceipt = Invoke-RestMethod -Uri "$ControlUrl/api/receipts/$($Before.id)" -Headers $AfterSessionHeaders -Method Get -TimeoutSec 10
    $ReceiptConsistent = $AfterReceipt.request_id -eq $BeforeReceipt.request_id -and $AfterReceipt.status -eq 'succeeded' -and [int64]$AfterReceipt.cost_microunits -eq 0
    Add-Check 'receipt survives restart' $ReceiptConsistent "request_id=$($AfterReceipt.request_id), status=$($AfterReceipt.status), cost=$($AfterReceipt.cost_microunits)"
  } catch {
    Add-Check 'receipt survives restart' $false $_.Exception.Message
  }

  try {
    $AfterBody = @{ model='smart-auto'; input='restart consistency after'; stream=$false } | ConvertTo-Json
    $After = Invoke-RestMethod -Uri "$GatewayUrl/v1/responses" -Headers $RelayHeaders -Method Post -ContentType 'application/json' -Body $AfterBody -TimeoutSec 30
    Add-Check 'post-restart dispatch' ([bool]$After.id) "Original Relay Key dispatched request $($After.id)"
  } catch {
    Add-Check 'post-restart dispatch' $false $_.Exception.Message
  }
} catch {
  $Report.violations += $_.Exception.Message
} finally {
  if ($Relay -and $Relay.relay_key.id -and $CleanupSessionToken) {
    try {
      Invoke-WebRequest -UseBasicParsing -Uri "$ControlUrl/api/relay-keys/$($Relay.relay_key.id)" -Headers @{ Authorization = "Bearer $CleanupSessionToken" } -Method Delete -TimeoutSec 10 | Out-Null
    } catch {
      $Report.violations += "temporary Relay Key cleanup failed: $($_.Exception.Message)"
    }
  }
  Save-Report
}

if (-not $Report.passed) {
  throw "Restart consistency gate failed. See $OutputPath"
}
Write-Output "Restart consistency gate passed. Report: $OutputPath"
