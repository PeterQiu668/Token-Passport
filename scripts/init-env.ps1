$ErrorActionPreference = 'Stop'

$projectRoot = Split-Path -Parent $PSScriptRoot
$templatePath = Join-Path $projectRoot '.env.example'
$envPath = Join-Path $projectRoot '.env'

if (Test-Path -LiteralPath $envPath) {
  Write-Output '.env already exists; no changes made.'
  exit 0
}

function New-RandomBase64([int]$Size) {
  $bytes = New-Object byte[] $Size
  $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
  try {
    $rng.GetBytes($bytes)
  } finally {
    $rng.Dispose()
  }
  [Convert]::ToBase64String($bytes)
}

$content = Get-Content -LiteralPath $templatePath -Raw
$content = $content.Replace('TP_MASTER_KEY_B64=REPLACE_WITH_32_BYTE_BASE64_KEY', "TP_MASTER_KEY_B64=$(New-RandomBase64 32)")
$content = $content.Replace('TP_RELAY_KEY_PEPPER_B64=REPLACE_WITH_32_BYTE_BASE64_KEY', "TP_RELAY_KEY_PEPPER_B64=$(New-RandomBase64 32)")
$content = $content.Replace('TP_INTERNAL_SERVICE_TOKEN=REPLACE_WITH_RANDOM_INTERNAL_SERVICE_TOKEN', "TP_INTERNAL_SERVICE_TOKEN=$(New-RandomBase64 48)")

[IO.File]::WriteAllText($envPath, $content, [Text.UTF8Encoding]::new($false))
Write-Output 'Created .env with random local-only secrets.'
