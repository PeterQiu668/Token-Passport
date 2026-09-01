param(
  [string[]]$Images = @(),
  [string]$DockerProject = 'token-passport',
  [string]$OutputDirectory = ''
)

$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $Root 'output\security\sbom' }
New-Item -ItemType Directory -Path $OutputDirectory -Force | Out-Null

function Write-SpdxDocument {
  param([string]$Name, [array]$Packages, [string]$Path)
  $Relationships = @()
  foreach ($Package in $Packages) {
    $Relationships += [ordered]@{ spdxElementId='SPDXRef-DOCUMENT'; relationshipType='DESCRIBES'; relatedSpdxElement=$Package.SPDXID }
  }
  $Document = [ordered]@{
    spdxVersion = 'SPDX-2.3'
    dataLicense = 'CC0-1.0'
    SPDXID = 'SPDXRef-DOCUMENT'
    name = $Name
    documentNamespace = "urn:uuid:$([guid]::NewGuid())"
    creationInfo = [ordered]@{ created=(Get-Date).ToUniversalTime().ToString('o'); creators=@('Tool: free-token-passport-sbom.ps1') }
    packages = $Packages
    relationships = $Relationships
  }
  $Document | ConvertTo-Json -Depth 20 | Set-Content -LiteralPath $Path -Encoding UTF8
}

function New-SpdxPackage {
  param([string]$Name, [string]$Version, [string]$Download, [string]$ID, [string]$Purpose = 'LIBRARY')
  if (-not $Version) { $Version = 'NOASSERTION' }
  if (-not $Download) { $Download = 'NOASSERTION' }
  return [ordered]@{
    name=$Name
    SPDXID=$ID
    versionInfo=$Version
    downloadLocation=$Download
    filesAnalyzed=$false
    licenseConcluded='NOASSERTION'
    licenseDeclared='NOASSERTION'
    copyrightText='NOASSERTION'
    primaryPackagePurpose=$Purpose
  }
}

$ProjectGo = Join-Path $Root '.tools\go\bin\go.exe'
if (Test-Path -LiteralPath $ProjectGo) {
  $Go = $ProjectGo
} else {
  $GoCommand = Get-Command go -ErrorAction SilentlyContinue
  if (-not $GoCommand) { throw 'Go SBOM cannot be generated: install the approved project-local Go runtime under .tools/go or put go on PATH.' }
  $Go = $GoCommand.Source
}

$VendorModules = Join-Path $Root 'vendor\modules.txt'
if (Test-Path -LiteralPath $VendorModules) {
  Push-Location $Root
  try {
    $MainModule = & $Go list -m -f '{{.Path}}|{{.Version}}|{{.Main}}'
    if ($LASTEXITCODE -ne 0 -or -not $MainModule) { throw 'go list -m failed for the main module.' }
  } finally { Pop-Location }
  $ModuleLines = @([string]$MainModule)
  foreach ($VendorLine in Get-Content -LiteralPath $VendorModules -Encoding UTF8) {
    if ($VendorLine -notmatch '^#\s+(\S+)\s+(v\S+)(?:\s+=>.*)?$') { continue }
    $ModuleLines += "$($Matches[1])|$($Matches[2])|false"
  }
  $ModuleLines = @($ModuleLines | Sort-Object -Unique)
  if ($ModuleLines.Count -lt 2) {
    throw 'vendor/modules.txt did not contain a complete module inventory.'
  }
} else {
  Push-Location $Root
  try {
    $ModuleLines = & $Go list -m -f '{{.Path}}|{{.Version}}|{{.Main}}' all
    if ($LASTEXITCODE -ne 0) { throw 'go list -m failed; Go SBOM was not generated.' }
  } finally { Pop-Location }
}
$GoPackages = @()
$Index = 0
foreach ($Line in $ModuleLines) {
  if (-not $Line.Trim()) { continue }
  $Parts = $Line -split '\|', 3
  if ($Parts.Count -ne 3 -or -not $Parts[0]) { throw "go list returned an invalid module record: $Line" }
  $ModulePath = $Parts[0]
  $ModuleVersion = $Parts[1]
  $ModuleMain = $Parts[2] -eq 'true'
  $Index++
  $Purpose = if ($ModuleMain) { 'APPLICATION' } else { 'LIBRARY' }
  $Download = if ($ModuleVersion) { "https://proxy.golang.org/$ModulePath/@v/$ModuleVersion.zip" } else { 'NOASSERTION' }
  if ($ModuleMain) { $Download = 'NOASSERTION' }
  $GoPackages += New-SpdxPackage -Name $ModulePath -Version $ModuleVersion -Download $Download -ID "SPDXRef-Go-$Index" -Purpose $Purpose
}
$GoPath = Join-Path $OutputDirectory 'go-modules.spdx.json'
Write-SpdxDocument -Name 'free-token-passport-go-modules' -Packages $GoPackages -Path $GoPath

$PackageJsons = @()
$RootPackage = Join-Path $Root 'package.json'
if (Test-Path -LiteralPath $RootPackage) { $PackageJsons += Get-Item -LiteralPath $RootPackage }
$AppsDirectory = Join-Path $Root 'apps'
if (Test-Path -LiteralPath $AppsDirectory) {
  $PackageJsons += Get-ChildItem -LiteralPath $AppsDirectory -Filter package.json -Recurse -File | Where-Object { $_.FullName -notmatch '[\\/]node_modules[\\/]' -and $_.FullName -notmatch '[\\/]dist[\\/]' }
}
$NodePackages = @()
$NodeIndex = 0
foreach ($PackageFile in $PackageJsons) {
  $Package = Get-Content -Raw -LiteralPath $PackageFile.FullName | ConvertFrom-Json
  $NodeIndex++
  $NodePackages += New-SpdxPackage -Name $Package.name -Version $Package.version -Download 'NOASSERTION' -ID "SPDXRef-Node-Root-$NodeIndex" -Purpose 'APPLICATION'
  $LockPath = Join-Path $PackageFile.DirectoryName 'package-lock.json'
  if (Test-Path -LiteralPath $LockPath) {
    $Lock = Get-Content -Raw -LiteralPath $LockPath | ConvertFrom-Json
    if ($Lock.packages) {
      foreach ($Property in $Lock.packages.PSObject.Properties) {
        if (-not $Property.Name -or -not $Property.Value.name) { continue }
        $NodeIndex++
        $Resolved = if ($Property.Value.resolved) { $Property.Value.resolved } else { 'NOASSERTION' }
        $Item = New-SpdxPackage -Name $Property.Value.name -Version $Property.Value.version -Download $Resolved -ID "SPDXRef-Node-$NodeIndex"
        if ($Property.Value.license) {
          $Item.licenseDeclared = [string]$Property.Value.license
          $Item.licenseConcluded = [string]$Property.Value.license
        }
        $NodePackages += $Item
      }
    }
  }
}
if ($NodePackages.Count -eq 0) { throw 'Node SBOM cannot be generated: no project package.json was found.' }
$NodePath = Join-Path $OutputDirectory 'node-packages.spdx.json'
Write-SpdxDocument -Name 'free-token-passport-node-packages' -Packages $NodePackages -Path $NodePath

if ($Images.Count -eq 0) {
  $ContainerIDs = @(& docker ps --filter "label=com.docker.compose.project=$DockerProject" --format '{{.ID}}')
  if ($LASTEXITCODE -ne 0) { throw 'Container SBOM discovery failed: docker ps returned an error.' }
  foreach ($ContainerID in $ContainerIDs) {
    $ImageID = & docker inspect --format '{{.Image}}' $ContainerID
    if ($LASTEXITCODE -ne 0 -or -not $ImageID) { throw "Container image discovery failed for container: $ContainerID" }
    $Images += [string]$ImageID
  }
  $Images = @($Images | Sort-Object -Unique)
}
if ($Images.Count -eq 0) { throw "Container SBOM cannot be generated: no running images were found for Docker project '$DockerProject'." }

$Syft = Get-Command syft -ErrorAction SilentlyContinue
$DockerSbomAvailable = $false
if (-not $Syft) {
  & docker sbom --help *> $null
  $DockerSbomAvailable = ($LASTEXITCODE -eq 0)
}
if (-not $Syft -and -not $DockerSbomAvailable) {
  throw 'Container SBOM tool missing. Install Anchore Syft (recommended: winget install Anchore.Syft) or install/enable the Docker Scout SBOM CLI plugin, then rerun scripts/sbom.ps1. Gate remains closed.'
}

$ContainerFiles = @()
foreach ($Image in $Images) {
  & docker image inspect $Image *> $null
  if ($LASTEXITCODE -ne 0) { throw "Container SBOM failed closed because image is unavailable: $Image" }
  $SafeName = ($Image -replace '[^A-Za-z0-9_.-]', '_')
  $Path = Join-Path $OutputDirectory "$SafeName.spdx.json"
  if ($Syft) {
    & $Syft.Source $Image -o "spdx-json=$Path"
  } else {
    & docker sbom $Image --format spdx-json --output $Path
  }
  if ($LASTEXITCODE -ne 0 -or -not (Test-Path -LiteralPath $Path)) { throw "Container SBOM generation failed: $Image" }
  try { Get-Content -Raw -LiteralPath $Path | ConvertFrom-Json | Out-Null } catch { throw "Container SBOM is not valid JSON: $Path" }
  $ContainerFiles += $Path
}

$Manifest = [ordered]@{
  schema_version='release0-sbom-manifest-v1'
  generated_at=(Get-Date).ToUniversalTime().ToString('o')
  generator=if ($Syft) { 'syft' } else { 'docker-sbom' }
  go=[ordered]@{ file=$GoPath; packages=$GoPackages.Count }
  node=[ordered]@{ file=$NodePath; packages=$NodePackages.Count }
  containers=[ordered]@{ files=$ContainerFiles; images=$Images; count=$ContainerFiles.Count }
  complete=($GoPackages.Count -gt 0 -and $NodePackages.Count -gt 0 -and $ContainerFiles.Count -eq $Images.Count)
}
$ManifestPath = Join-Path $OutputDirectory 'manifest.json'
$Manifest | ConvertTo-Json -Depth 10 | Set-Content -LiteralPath $ManifestPath -Encoding UTF8
if (-not $Manifest.complete) { throw "SBOM manifest is incomplete: $ManifestPath" }
Write-Output "SBOM gate passed. Manifest: $ManifestPath"
