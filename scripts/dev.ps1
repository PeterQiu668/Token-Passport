param(
  [ValidateSet('init','up','down','test','logs','ps','contracts','smoke','e2e')]
  [string]$Command = 'up'
)

$ErrorActionPreference = 'Stop'
$ProjectRoot = Split-Path -Parent $PSScriptRoot
Push-Location $ProjectRoot
try {
  switch ($Command) {
    'init' { & (Join-Path $PSScriptRoot 'init-env.ps1') }
    'up' { docker compose up --build -d }
    'down' { docker compose down }
    'logs' { docker compose logs -f --tail 200 }
    'ps' { docker compose ps }
    'contracts' { node .\scripts\validate-contracts.mjs }
    'smoke' { & (Join-Path $PSScriptRoot 'smoke.ps1') }
    'e2e' { & (Join-Path $PSScriptRoot 'e2e-release0.ps1') }
    'test' {
      node .\scripts\validate-contracts.mjs
      docker build -f .\deploy\test.Dockerfile -t token-passport-test:local .
    }
  }
} finally {
  Pop-Location
}
