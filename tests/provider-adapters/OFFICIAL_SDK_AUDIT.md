# Official SDK and Adapter Audit

Checked: 2026-09-01

## Existing SDK coverage

tests/sdk/official_sdk_smoke.py uses the official OpenAI and Anthropic Python
SDKs against Token Passport's northbound Gateway. It covers OpenAI Responses,
OpenAI Chat Completions, Anthropic Messages, streaming, authentication errors,
receipt lookup, and Relay Key revocation. SDK automatic retries are disabled.

That smoke does not test outbound calls from transport-adapter to a real
Provider. It therefore cannot satisfy Stage 3 real-Provider acceptance.

## Outbound adapter result

The Go module currently has no OpenAI or Anthropic Go SDK dependency. The Stage
3 outbound adapters implement the providers' official HTTP wire contracts
inside the allowed transport scope:

- DeepSeek/OpenAI-compatible Chat Completions: Bearer BYOK, non-stream JSON,
  SSE, tool calls, stream usage, OpenAI and DeepSeek cache usage fields.
- Anthropic Messages: x-api-key BYOK plus anthropic-version, non-stream JSON,
  named SSE events, tool_use/input_json_delta, and cache usage fields.

No dependency or root go.mod change was made. No shared subscription,
cross-user credential borrowing, free-quota bypass, or account automation was
added.

## Live verification gate

BLOCKED: no user-owned DeepSeek or Anthropic API key was supplied to this task.
Only deterministic fixtures and local contract tests were executed. See
live-status.json. A future live run must use an explicitly supplied test BYOK,
must not persist it in source or reports, and must record Provider request IDs
only as fingerprints.