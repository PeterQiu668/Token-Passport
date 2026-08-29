# Transport Adapter

Release 0 outbound execution service. It accepts an already selected route at
`POST /internal/v1/dispatch`, consumes the route's one-time credential grant,
validates and pins the provider target, and maps OpenAI-compatible responses to
canonical events.

The adapter does not select routes, retry another provider, or perform fallback.
It rejects fields that cannot be represented without loss.

## Security boundaries

- `ALLOWED_PROVIDER_HOSTS` is an exact `host[:port]` allowlist. Wildcards, IP
  literals, URL components, localhost, metadata names, and internal names fail.
- Every DNS answer must be public. The only exception is the exact configured
  mock host in development.
- The validated IP set is pinned into the outbound transport. Redirects and
  proxy environment variables are ignored.
- Credential grants are bound to tenant, user, request, connection, and target
  host, then consumed once. A mismatched consume attempt burns the grant.
- Request logs contain method, path, status, duration, and safe identifiers only.
  Authorization, provider credentials, prompts, and response bodies are omitted.

## Development configuration

Required production variables:

```text
ALLOWED_PROVIDER_HOSTS=api.provider.example
CONTROL_API_URL=http://control-plane:8081
INTERNAL_AUTH_TOKEN=<internal-service-token>
```

For isolated testing with `mock-provider`:

```text
PASSPORT_ENV=development
ALLOWED_PROVIDER_HOSTS=mock-provider:8083
ALLOW_INSECURE_PROVIDER_HTTP=true
MOCK_PROVIDER_URL=http://mock-provider:8083
DEV_MOCK_SCENARIOS_ENABLED=true
MOCK_SCENARIO_TOKEN=<at-least-24-characters>
DEV_MOCK_GRANTS_ENABLED=true
DEV_GRANT_ADMIN_TOKEN=<at-least-24-characters>
```

Build from the repository root so the module and canonical package are present.
The image build fails when formatting, `go vet`, tests, or compilation fail:

```powershell
docker build -f services/transport-adapter/Dockerfile -t token-passport/transport-adapter:r0 .
```

The test-only request header is `X-Passport-Test-Scenario`. Supported values are
`success`, `401`, `429`, `500`, `timeout`, and `mid-stream-failure` (`midstream`
is accepted as an alias). The adapter forwards it only to the exact configured
mock host in development and adds the private mock scenario token.
