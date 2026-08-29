param(
  [string]$SbomDirectory = '',
  [string]$OutputDirectory = '',
  [string[]]$AllowedLicenses = @('MIT','Apache-2.0','BSD-2-Clause','BSD-3-Clause','BSD-3-Clause-Attribution','BSD-4-Clause','ISC','MPL-2.0','CC0-1.0','CC-BY-3.0','Unlicense','Zlib','0BSD','BlueOak-1.0.0','ICU','X11','Artistic-2.0','OLDAP-2.8','PostgreSQL','Unicode-DFS-2016'),
  [string[]]$DeniedLicensePatterns = @('AGPL','SSPL','BUSL','Commons-Clause'),
  [string[]]$ReciprocalReviewPatterns = @('GPL','LGPL'),
  [bool]$FailOnUnknown = $true
)

$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
if (-not $SbomDirectory) { $SbomDirectory = Join-Path $Root 'output\security\sbom' }
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $Root 'output\security\licenses' }
New-Item -ItemType Directory -Path $OutputDirectory -Force | Out-Null

$ManifestPath = Join-Path $SbomDirectory 'manifest.json'
if (-not (Test-Path -LiteralPath $ManifestPath)) {
  throw "SBOM manifest missing: $ManifestPath. Run scripts/sbom.ps1 first. License gate remains closed."
}
$Manifest = Get-Content -Raw -LiteralPath $ManifestPath | ConvertFrom-Json
if (-not $Manifest.complete -or -not $Manifest.go.file -or -not $Manifest.node.file -or $Manifest.containers.count -lt 1) {
  throw 'SBOM manifest does not cover Go, Node, and at least one container image. License gate remains closed.'
}

function Get-LicenseStatus([string]$Expression) {
  if (-not $Expression -or $Expression -eq 'NOASSERTION' -or $Expression -eq 'NONE') { return 'unknown' }
  foreach ($Pattern in $DeniedLicensePatterns) {
    if ($Expression -match [regex]::Escape($Pattern)) { return 'denied' }
  }
  foreach ($Pattern in $ReciprocalReviewPatterns) {
    if ($Expression -match [regex]::Escape($Pattern)) { return 'reciprocal-review' }
  }
  $Tokens = @($Expression -replace '[()]', ' ' -split '\s+(?:AND|OR|WITH)\s+|\s+' | Where-Object { $_ -and $_ -notmatch '^(AND|OR|WITH)$' })
  foreach ($Token in $Tokens) {
    if ($Token -match '^LicenseRef-') { return 'unknown' }
    if ($AllowedLicenses -notcontains $Token) { return 'review' }
  }
  return 'allowed'
}

$Files = @($Manifest.go.file, $Manifest.node.file) + @($Manifest.containers.files)
$Items = @()
$Violations = @()
foreach ($File in $Files) {
  if (-not (Test-Path -LiteralPath $File)) { $Violations += "SBOM file missing: $File"; continue }
  $Document = Get-Content -Raw -LiteralPath $File | ConvertFrom-Json
  foreach ($Package in @($Document.packages)) {
    if (-not $Package) { continue }
    $Purpose = [string]$Package.primaryPackagePurpose
    $Expression = [string]$Package.licenseConcluded
    if (-not $Expression -or $Expression -eq 'NOASSERTION') { $Expression = [string]$Package.licenseDeclared }
    $Status = Get-LicenseStatus $Expression
    $IsProjectRoot = $Purpose -eq 'APPLICATION' -and ($File -eq $Manifest.go.file -or $File -eq $Manifest.node.file)
    if ($IsProjectRoot -and $Status -eq 'unknown') { $Status = 'project-owned' }
    $Item = [ordered]@{
      source_file=$File
      name=[string]$Package.name
      version=[string]$Package.versionInfo
      license=$Expression
      purpose=$Purpose
      policy_status=$Status
    }
    $Items += [pscustomobject]$Item
    if ($Status -eq 'denied' -or $Status -eq 'review' -or $Status -eq 'reciprocal-review' -or ($Status -eq 'unknown' -and $FailOnUnknown)) {
      $Violations += "$($Item.name)@$($Item.version): license '$Expression' is $Status"
    }
  }
}

$Summary = [ordered]@{}
foreach ($Group in ($Items | Group-Object policy_status)) { $Summary[$Group.Name] = $Group.Count }
$Report = [ordered]@{
  schema_version='release0-license-report-v1'
  generated_at=(Get-Date).ToUniversalTime().ToString('o')
  fail_on_unknown=$FailOnUnknown
  allowed_licenses=$AllowedLicenses
  denied_patterns=$DeniedLicensePatterns
  reciprocal_review_patterns=$ReciprocalReviewPatterns
  summary=$Summary
  packages=$Items
  violations=@($Violations | Sort-Object -Unique)
  passed=($Violations.Count -eq 0)
}
$JsonPath = Join-Path $OutputDirectory 'licenses.json'
$CsvPath = Join-Path $OutputDirectory 'licenses.csv'
$Report | ConvertTo-Json -Depth 12 | Set-Content -LiteralPath $JsonPath -Encoding UTF8
$Items | Export-Csv -LiteralPath $CsvPath -NoTypeInformation -Encoding UTF8
if (-not $Report.passed) { throw "License gate failed with $($Report.violations.Count) issue(s). See $JsonPath" }
Write-Output "License gate passed. JSON: $JsonPath; CSV: $CsvPath"
