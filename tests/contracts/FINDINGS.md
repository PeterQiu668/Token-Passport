# Protocol QA Findings

> Resolution 2026-08-27: P0-001 through P0-006 were fixed by the lead agent.
> The dependency-free protocol audit now passes 10/10. Go overlay tests still
> require the Go 1.27 compile gate. The original findings below are retained as
> regression evidence.

Review scope: AC-030 through AC-036, canonical contracts, gateway
normalize/render, and transport mapping. Production code was not modified.

## Release blockers

### P0-001 - Canonical event state machine accepts an invalid first event

`eventValidator.validate` checks request id, increasing sequence, terminal
state, and the event enum, but does not require `response.created` to be the
first event. A stream can therefore begin with `content.delta`, `tool_call.delta`
or `usage.completed`, contrary to AC-035.

Evidence: `services/gateway/internal/gateway/render.go:150-175` and
`TestAC035CanonicalStateMachineRejectsDeltaBeforeCreated`.

### P0-002 - Anthropic tool SSE omits `content_block_start`

The renderer calls `toolIndex` before checking whether the tool id exists.
`toolIndex` inserts the id, so the following existence check is always true and
the start frame is skipped. The resulting order is not a valid Anthropic tool
block lifecycle.

Evidence: `services/gateway/internal/gateway/render.go:322-329` and
`TestAC035AnthropicToolStreamHasStartDeltaStopOrder`.

### P0-003 - Streaming tool identity and completion are incomplete

OpenAI-compatible tool chunks commonly identify a call by index after the
first chunk. The transport emits each chunk directly without retaining the
index-to-id/name binding, so later deltas may have an empty id/name. It also
never emits `tool_call.completed`; consequently the Anthropic renderer cannot
reliably emit `content_block_stop`.

Evidence: `services/transport-adapter/upstream.go:139-167` and
`TestAC035ToolStreamKeepsIdentityAndEmitsCompleted`.

### P0-004 - JSON schema response format is silently dropped

Gateway normalization preserves `response_format.json_schema` in Canonical IR,
but `openAIRequest` and `mapCanonicalRequest` neither map it nor reject it.
The selected transport can therefore send a different request than the caller
specified, violating strict mode and AC-036.

Evidence: `services/transport-adapter/mapping.go:10-52`,
`services/transport-adapter/types.go:72-79`, and
`TestAC036JSONSchemaIsMappedExactlyOrRejected`.

### P0-005 - No image-capable provider transport path

All three ingress normalizers preserve image blocks, but the only transport
adapter rejects every image block through its default branch. Rejection is
correct for a non-vision route, but AC-034 also requires a supported vision
route to preserve media type, order, and ownership; that path and capability
contract do not yet exist.

Evidence: `services/gateway/internal/gateway/normalize.go:199-202,365-369,468-481`
and `services/transport-adapter/mapping.go:17-42`.

### P0-006 - Responses SSE lifecycle is incomplete

The Responses renderer emits `response.created`, text/function deltas, and a
terminal event, but it does not announce or close output items and content
parts. `response.output_text.delta` can reference an item that was never added,
which is insufficient evidence for AC-030 official SDK stream compatibility.

Evidence: `services/gateway/internal/gateway/render.go:264-282` and the source
audit test `AC-030 Responses SSE provides item/content lifecycle around text deltas`.

## Passing review points

- Unknown JSON fields are rejected by strict decoders.
- Responses, Chat, and Messages ingress paths preserve text, tools, tool
  results, image references, and JSON schema into Canonical IR.
- Non-stream transport mapping preserves text, tool schemas, calls, and results.
- Unsupported media reaches `UNSUPPORTED_FEATURE` instead of being flattened.
- Canonical event schema records usage confidence.

## Execution note

The dependency-free Node audit ran on 2026-08-27: 10 tests, 4 passed and 6
failed. The six failures correspond to P0-001 through P0-006 above; fixture,
schema, ingress mapping, and non-stream tool mapping checks passed.

Go is not available on this shell's `PATH`, so the overlay test source is
delivered but cannot be executed in this QA task. Run
`node tests/contracts/run-go-overlay.mjs` in the Lead environment that has Go
1.27; the runner does not require Docker and does not modify production
directories.
