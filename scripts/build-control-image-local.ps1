$ErrorActionPreference = "Stop"

$Root = Resolve-Path (Join-Path $PSScriptRoot "..")
$Go = Join-Path $Root ".tools\go\bin\go.exe"
$BuildDir = Join-Path $Root ".cache\control-api-image"
$Binary = Join-Path $BuildDir "control-api"

if (-not (Test-Path -LiteralPath $Go)) {
    throw "Project Go runtime not found: $Go"
}

New-Item -ItemType Directory -Force -Path $BuildDir | Out-Null

$env:GOTELEMETRY = "off"
$env:GOCACHE = Join-Path $Root ".cache\go-build"

Push-Location $Root
try {
    & $Go test -p=1 -mod=vendor ./services/control-api/...
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    $env:GOOS = "linux"
    $env:GOARCH = "amd64"
    $env:CGO_ENABLED = "0"
    & $Go build -p=1 -mod=vendor -trimpath -ldflags="-s -w" -o $Binary ./services/control-api
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    @'
FROM scratch
COPY control-api /control-api
USER 65532:65532
EXPOSE 8081
ENTRYPOINT ["/control-api"]
'@ | Set-Content -LiteralPath (Join-Path $BuildDir "Dockerfile") -Encoding ASCII

    docker build --tag token-passport-control-api:latest $BuildDir
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    docker image inspect token-passport-control-api:latest --format 'built={{.Created}} id={{.Id}}'
}
finally {
    Pop-Location
}
