# Provider Adapter Verification

The fixtures in this directory are deterministic protocol samples. They do not
represent a successful real Provider integration.

Coverage:

- Canonical request to OpenAI-compatible and Anthropic-native request bodies.
- Provider authentication header separation.
- Non-stream text, tool call, and provider-reported usage.
- SSE text and tool argument deltas, completion, usage, and route lock.
- 401 no retry.
- 429 no adapter retry with Retry-After preserved.
- 5xx and timeout bounded retry on the same exact selected route.
- Error message, API key, and raw Provider request-ID redaction.

Run the Go suite from the repository root:

    .\.tools\go\bin\go.exe test -count=1 ./services/transport-adapter

Run the static scoped contract check:

    node --test tests/provider-adapters/contract-static.test.mjs

Real DeepSeek and Anthropic calls remain BLOCKED until the operator supplies
user-owned test BYOK credentials through the normal credential-grant path.