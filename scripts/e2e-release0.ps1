param(
  [string]$GatewayUrl = 'http://127.0.0.1:18080',
  [string]$ControlUrl = 'http://127.0.0.1:18081'
)

$ErrorActionPreference = 'Stop'

function Invoke-Protocol {
  param(
    [string]$Name,
    [string]$Path,
    [hashtable]$Headers,
    [hashtable]$Body,
    [string]$ObjectField,
    [string]$ObjectValue
  )
  $payload = $Body | ConvertTo-Json -Depth 10
  $result = Invoke-RestMethod -Uri "$GatewayUrl$Path" -Headers $Headers -Method Post -ContentType 'application/json' -Body $payload
  if (-not $result.id) { throw "$Name did not return a request id" }
  if ($ObjectField -and $result.$ObjectField -ne $ObjectValue) {
    throw "$Name returned unexpected $ObjectField=$($result.$ObjectField)"
  }
  Write-Output "$Name non-stream OK id=$($result.id)"
}

function Invoke-Stream {
  param(
    [string]$Name,
    [string]$Path,
    [hashtable]$Headers,
    [hashtable]$Body,
    [string]$CompletionPattern
  )
  $payload = $Body | ConvertTo-Json -Depth 10
  $content = (Invoke-WebRequest -UseBasicParsing -Uri "$GatewayUrl$Path" -Headers $Headers -Method Post -ContentType 'application/json' -Body $payload).Content
  if ($content -notmatch $CompletionPattern) { throw "$Name stream completion marker missing" }
  Write-Output "$Name SSE OK"
}

$session = Invoke-RestMethod -Uri "$ControlUrl/api/auth/session" -Method Post -ContentType 'application/json' -Body '{"role":"owner"}'
$sessionHeaders = @{ Authorization = "Bearer $($session.token)" }
$relay = Invoke-RestMethod -Uri "$ControlUrl/api/relay-keys" -Headers $sessionHeaders -Method Post -ContentType 'application/json' -Body '{"name":"three-protocol-e2e"}'
$openAIHeaders = @{ Authorization = "Bearer $($relay.secret)" }
$anthropicHeaders = @{ 'x-api-key' = $relay.secret; 'anthropic-version' = '2023-06-01' }

try {
  Invoke-Protocol 'Responses' '/v1/responses' $openAIHeaders `
    @{ model='smart-auto'; input='responses protocol'; stream=$false } 'object' 'response'
  Invoke-Protocol 'Chat' '/v1/chat/completions' $openAIHeaders `
    @{ model='smart-auto'; messages=@(@{ role='user'; content='chat protocol' }); stream=$false } 'object' 'chat.completion'
  Invoke-Protocol 'Messages' '/v1/messages' $anthropicHeaders `
    @{ model='smart-auto'; max_tokens=64; messages=@(@{ role='user'; content='messages protocol' }); stream=$false } 'type' 'message'

  Invoke-Stream 'Responses' '/v1/responses' $openAIHeaders `
    @{ model='smart-auto'; input='responses stream'; stream=$true } 'response.completed'
  Invoke-Stream 'Chat' '/v1/chat/completions' $openAIHeaders `
    @{ model='smart-auto'; messages=@(@{ role='user'; content='chat stream' }); stream=$true } '\[DONE\]'
  Invoke-Stream 'Messages' '/v1/messages' $anthropicHeaders `
    @{ model='smart-auto'; max_tokens=64; messages=@(@{ role='user'; content='messages stream' }); stream=$true } 'message_stop'
}
finally {
  if ($relay.relay_key.id) {
    Invoke-WebRequest -UseBasicParsing -Uri "$ControlUrl/api/relay-keys/$($relay.relay_key.id)" -Headers $sessionHeaders -Method Delete | Out-Null
  }
}
