param(
  [string]$Python = '',
  [string]$GatewayUrl = 'http://127.0.0.1:18080',
  [string]$ControlUrl = 'http://127.0.0.1:18081',
  [string]$OutputDir = ''
)

$ErrorActionPreference = 'Stop'
$Root = Split-Path -Parent $PSScriptRoot
if (-not $Python) { $Python = Join-Path $Root '.venv\Scripts\python.exe' }
if (-not $OutputDir) { $OutputDir = Join-Path $Root 'output\sdk' }
$LockFile = Join-Path $Root 'tests\sdk\requirements.lock'

if (-not (Test-Path -LiteralPath $Python)) {
  throw "Project Python environment missing: $Python. Create .venv and install tests/sdk/requirements.lock first."
}
if (-not (Test-Path -LiteralPath $LockFile)) {
  throw "SDK lock file missing: $LockFile"
}

$env:PASSPORT_SDK_GATEWAY_URL = $GatewayUrl
$env:PASSPORT_SDK_CONTROL_URL = $ControlUrl
$env:PYTHONDONTWRITEBYTECODE = '1'

& $Python -m pip check
if ($LASTEXITCODE -ne 0) { throw 'Project SDK environment has broken dependencies.' }

$VersionCheck = @'
from importlib.metadata import version
expected = {"openai": "3.5.0", "anthropic": "1.1.0"}
actual = {name: version(name) for name in expected}
assert actual == expected, f"SDK version drift: expected {expected}, got {actual}"
print("SDK versions:", actual)
'@
$VersionCheck | & $Python -
if ($LASTEXITCODE -ne 0) { throw 'Approved OpenAI and Anthropic SDK versions do not match the lock.' }

& $Python (Join-Path $Root 'tests\sdk\official_sdk_smoke.py') --output-dir $OutputDir
if ($LASTEXITCODE -ne 0) { throw "Official SDK smoke failed with exit code $LASTEXITCODE" }
