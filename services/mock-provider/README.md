# Mock Provider

Deterministic OpenAI-compatible provider used only by Release 0 development and
acceptance tests. It implements `POST /v1/chat/completions` and never calls an
external network.

## Scenarios

Set `X-Passport-Mock-Scenario` to one of:

| Scenario | Behavior |
| --- | --- |
| `success` | JSON completion, or a complete SSE stream when `stream=true` |
| `401` | Provider authentication failure |
| `429` | Rate limit response with `Retry-After: 1` |
| `500` | Provider internal failure |
| `timeout` | Waits for `MOCK_TIMEOUT_DELAY` (45s by default), respecting request cancellation; the Release 0 transport deadline fires first |
| `mid-stream-failure` / `midstream` | Sends one visible delta, then closes without finish or `[DONE]` |

Every scenario, including success, requires
`X-Passport-Mock-Scenario-Token` to equal `MOCK_SCENARIO_TOKEN`. The token must
be at least 24 characters. Logs exclude Authorization, scenario tokens, and
request bodies.

## Build and run

Build from the repository root. The image build checks formatting, `go vet`,
tests, and compilation:

```powershell
docker build -f services/mock-provider/Dockerfile -t token-passport/mock-provider:r0 .
docker run --rm -p 8083:8083 -e "MOCK_SCENARIO_TOKEN=replace-with-24-plus-characters" token-passport/mock-provider:r0
```

The image runs as UID/GID 65532 and exposes port 8083. It is a test fixture, not
a production provider proxy.
