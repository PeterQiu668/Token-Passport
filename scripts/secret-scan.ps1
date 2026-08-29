$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
$Patterns = @(
  'sk-[A-Za-z0-9_-]{20,}',
  'sk-ant-[A-Za-z0-9_-]{20,}',
  'gsk_[A-Za-z0-9]{20,}',
  'AIza[0-9A-Za-z_-]{30,}',
  'Bearer\s+[A-Za-z0-9._~-]{24,}'
)
$Globs = @('-g','!node_modules/**','-g','!dist/**','-g','!coverage/**','-g','!previews/**','-g','!.git/**')

Push-Location $Root
try {
  $findings = @()
  foreach ($pattern in $Patterns) {
    $result = & rg -n --pcre2 @Globs -- $pattern . 2>$null
    if ($LASTEXITCODE -eq 0) { $findings += $result }
    elseif ($LASTEXITCODE -gt 1) { throw "rg failed while scanning pattern: $pattern" }
  }
  if ($findings.Count -gt 0) {
    $findings | ForEach-Object { Write-Error $_ }
    exit 1
  }
  Write-Output 'Secret scan passed: no provider-like credentials found.'
} finally {
  Pop-Location
}
