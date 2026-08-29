param(
  [string]$GatewayUrl = 'http://127.0.0.1:18080',
  [string]$ControlUrl = 'http://127.0.0.1:18081'
)
$ErrorActionPreference = 'Stop'

$health = Invoke-RestMethod -Uri "$GatewayUrl/healthz" -Method Get
if ($health.status -ne 'ok') { throw 'Gateway health check failed' }

$session = Invoke-RestMethod -Uri "$ControlUrl/api/auth/session" -Method Post -ContentType 'application/json' -Body '{"role":"owner"}'
$sessionHeaders = @{ Authorization = "Bearer $($session.token)" }
$relay = Invoke-RestMethod -Uri "$ControlUrl/api/relay-keys" -Headers $sessionHeaders -Method Post -ContentType 'application/json' -Body '{"name":"release-zero-smoke"}'
$relayHeaders = @{ Authorization = "Bearer $($relay.secret)" }

try {
  $models = Invoke-RestMethod -Uri "$GatewayUrl/v1/models" -Headers $relayHeaders -Method Get
  if (-not $models.data -or $models.data.Count -lt 1) { throw 'No model aliases returned' }

  $body = @{ model='smart-auto'; input='release zero smoke'; stream=$false } | ConvertTo-Json
  $response = Invoke-RestMethod -Uri "$GatewayUrl/v1/responses" -Headers $relayHeaders -Method Post -ContentType 'application/json' -Body $body
  if (-not $response.id) { throw 'Response smoke failed' }

  $receipt = Invoke-RestMethod -Uri "$ControlUrl/api/receipts/$($response.id)" -Headers $sessionHeaders -Method Get
  if ($receipt.status -ne 'succeeded') { throw "Receipt is not succeeded: $($receipt.status)" }
  if ($receipt.provider_id -and $receipt.provider_id -ne 'mock-free') { throw "Unexpected provider: $($receipt.provider_id)" }
  if ([int64]$receipt.cost_microunits -ne 0) { throw "Free-only receipt has non-zero cost: $($receipt.cost_microunits)" }

  Write-Output "Smoke passed: $($response.id); receipt=$($receipt.status); cost=$($receipt.cost_microunits)"
}
finally {
  if ($relay.relay_key.id) {
    Invoke-WebRequest -UseBasicParsing -Uri "$ControlUrl/api/relay-keys/$($relay.relay_key.id)" -Headers $sessionHeaders -Method Delete | Out-Null
  }
}
