[CmdletBinding()]
param(
  [string]$OutputDirectory = "output/go-live/stage-2",
  [string]$RedisImage = "redis:8-alpine",
  [switch]$KeepRedis
)

$ErrorActionPreference = "Stop"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
if (-not [System.IO.Path]::IsPathRooted($OutputDirectory)) {
  $OutputDirectory = Join-Path $RepoRoot $OutputDirectory
}
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null

$Timestamp = Get-Date -Format "yyyyMMdd-HHmmss"
$ContainerName = "tp-stage2-gate-$PID"
$GoOutput = Join-Path $OutputDirectory "go-test-$Timestamp.jsonl"
$VetOutput = Join-Path $OutputDirectory "go-vet-$Timestamp.txt"
$ReportPath = Join-Path $OutputDirectory "stage2-gate-$Timestamp.json"
$ManifestPath = Join-Path $RepoRoot "tests/go-live/stage2/acceptance.json"
$Go = Join-Path $RepoRoot ".tools/go/bin/go.exe"
$StartedRedis = $false
$TestExit = -1
$VetExit = -1
$RedisAddress = $null
$RedisVersion = $null
$Failure = $null

if (-not (Test-Path -LiteralPath $Go)) {
  throw "Project Go runtime not found: $Go"
}
if (-not (Test-Path -LiteralPath $ManifestPath)) {
  throw "Stage 2 acceptance manifest not found: $ManifestPath"
}

try {
  # Docker returns a non-zero exit code when removing a missing container. List
  # first so a stale-name cleanup can never abort the gate before Go runs.
  $ExistingContainer = @(docker container ls -a --filter "name=^/$ContainerName$" --format "{{.Names}}")
  if ($LASTEXITCODE -ne 0) {
    throw "Could not inspect existing Stage 2 containers"
  }
  if ($ExistingContainer -contains $ContainerName) {
    docker rm -f $ContainerName | Out-Null
    if ($LASTEXITCODE -ne 0) {
      throw "Could not remove stale Stage 2 Redis container"
    }
  }

  $ContainerID = docker run --rm -d --name $ContainerName -p "127.0.0.1::6379" $RedisImage redis-server --save "" --appendonly no
  if ($LASTEXITCODE -ne 0 -or [string]::IsNullOrWhiteSpace($ContainerID)) {
    throw "Could not start isolated Stage 2 Redis"
  }
  $StartedRedis = $true

  $Ready = $false
  for ($Attempt = 0; $Attempt -lt 30; $Attempt++) {
    $Ping = docker exec $ContainerName redis-cli ping 2>$null
    if ($LASTEXITCODE -eq 0 -and $Ping -eq "PONG") {
      $Ready = $true
      break
    }
    Start-Sleep -Milliseconds 250
  }
  if (-not $Ready) {
    throw "Stage 2 Redis did not become ready"
  }

  $PortLine = docker port $ContainerName "6379/tcp"
  if ($LASTEXITCODE -ne 0 -or $PortLine -notmatch ":(\d+)$") {
    throw "Could not resolve isolated Redis host port"
  }
  $RedisAddress = "127.0.0.1:$($Matches[1])"
  $RedisVersion = (docker exec $ContainerName redis-server --version).Trim()

  $CacheRoot = Join-Path $RepoRoot ".cache"
  $env:APPDATA = Join-Path $CacheRoot "appdata"
  $env:GOCACHE = Join-Path $CacheRoot "go-build"
  $env:GOMODCACHE = Join-Path $CacheRoot "go-mod"
  $env:GATEWAY_TEST_REDIS_ADDR = $RedisAddress
  New-Item -ItemType Directory -Force -Path $env:APPDATA,$env:GOCACHE,$env:GOMODCACHE | Out-Null

  Push-Location $RepoRoot
  try {
    & $Go test -json -count=1 ./services/gateway/... 2>&1 | Tee-Object -FilePath $GoOutput | Out-Null
    $TestExit = $LASTEXITCODE
    & $Go vet ./services/gateway/... 2>&1 | Tee-Object -FilePath $VetOutput | Out-Null
    $VetExit = $LASTEXITCODE
    if (-not (Test-Path -LiteralPath $VetOutput)) {
      "go vet ./services/gateway/... exit_code=$VetExit; diagnostics=none" | Set-Content -LiteralPath $VetOutput -Encoding UTF8
    }
  }
  finally {
    Pop-Location
  }
}
catch {
  $Failure = $_.Exception.Message
}
finally {
  if ($StartedRedis -and -not $KeepRedis) {
    $ExistingContainer = @(docker container ls -a --filter "name=^/$ContainerName$" --format "{{.Names}}" 2>$null)
    if ($LASTEXITCODE -eq 0 -and $ExistingContainer -contains $ContainerName) {
      docker rm -f $ContainerName 2>$null | Out-Null
    }
  }
}

$Manifest = Get-Content -LiteralPath $ManifestPath -Raw -Encoding UTF8 | ConvertFrom-Json
$Events = @()
if (Test-Path -LiteralPath $GoOutput) {
  foreach ($Line in Get-Content -LiteralPath $GoOutput -Encoding UTF8) {
    try {
      $Events += $Line | ConvertFrom-Json
    }
    catch {
      # Non-JSON tool diagnostics remain in the raw evidence and fail the gate below.
    }
  }
}
$RequiredTests = @($Manifest.acceptance | ForEach-Object { $_.required_tests } | Select-Object -Unique)
$TestResults = @()
foreach ($TestName in $RequiredTests) {
  $Terminal = $Events | Where-Object { $_.Test -eq $TestName -and $_.Action -in @("pass","fail","skip") } | Select-Object -Last 1
  $Action = "missing"
  $Elapsed = $null
  if ($null -ne $Terminal) {
    $Action = $Terminal.Action
    $Elapsed = $Terminal.Elapsed
  }
  $TestResults += [ordered]@{ name=$TestName; action=$Action; elapsed_seconds=$Elapsed }
}

$SensitivePattern = "(?i)(authorization\s*[:=]|bearer\s+[A-Za-z0-9._-]{8,}|sk-[A-Za-z0-9]{8,})"
$SensitiveMatches = @()
foreach ($EvidencePath in @($GoOutput,$VetOutput)) {
  if (Test-Path -LiteralPath $EvidencePath) {
    $MatchesFound = Select-String -LiteralPath $EvidencePath -Pattern $SensitivePattern -AllMatches
    if ($MatchesFound) {
      $SensitiveMatches += Split-Path -Leaf $EvidencePath
    }
  }
}

$RequiredPassed = @($TestResults | Where-Object { $_.action -ne "pass" }).Count -eq 0
$Passed = $TestExit -eq 0 -and $VetExit -eq 0 -and $RequiredPassed -and $SensitiveMatches.Count -eq 0 -and $null -eq $Failure
$Report = [ordered]@{
  schema_version = "token-passport-stage2-gate-v1"
  stage = 2
  started_at = $Timestamp
  finished_at = (Get-Date).ToUniversalTime().ToString("o")
  passed = $Passed
  acceptance = [ordered]@{
    "AC-069" = [ordered]@{ passed=$RequiredPassed; evidence="real Redis six-scope atomic rate and concurrency competition" }
    "AC-070" = [ordered]@{ passed=($TestResults | Where-Object { $_.name -eq "TestStage2StrictestRuleAnd429Integration" }).action -eq "pass"; evidence="strictest policy, HTTP 429, Retry-After, explanation headers" }
    "AC-071" = [ordered]@{ passed=($TestResults | Where-Object { $_.name -eq "TestStage2SSEClientCancelReleasesRedisLeasesIntegration" }).action -eq "pass"; evidence="413, bounded leases, SSE cancellation release, Redis fail closed" }
  }
  redis = [ordered]@{
    image = $RedisImage
    version = $RedisVersion
    binding = "127.0.0.1 ephemeral port"
    persisted = $false
  }
  commands = [ordered]@{
    go_test_exit_code = $TestExit
    go_vet_exit_code = $VetExit
  }
  required_tests = $TestResults
  security = [ordered]@{
    sensitive_evidence_matches = @($SensitiveMatches)
    plaintext_keys_recorded = $false
  }
  boundary = [ordered]@{
    stage_7_capacity_claimed = $false
    excluded = @("4 vCPU / 8 GB curves","500 RPS 10-minute load","1000 SSE 10-minute load","two-hour soak")
  }
  artifacts = [ordered]@{
    go_test = Split-Path -Leaf $GoOutput
    go_vet = Split-Path -Leaf $VetOutput
  }
  failure = $Failure
}
$Report | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath $ReportPath -Encoding UTF8

if (-not $Passed) {
  throw "Stage 2 gate failed. Report: $ReportPath"
}
Write-Output "Stage 2 gate passed. Report: $ReportPath"
