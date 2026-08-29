import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "../..");
const fixturesDir = join(root, "tests/fixtures");

const read = (path) => readFileSync(join(root, path), "utf8");
const normalize = read("services/gateway/internal/gateway/normalize.go");
const gatewayServer = read("services/gateway/internal/gateway/server.go");
const render = read("services/gateway/internal/gateway/render.go");
const transportMap = read("services/transport-adapter/mapping.go");
const transportTypes = read("services/transport-adapter/types.go");
const upstream = read("services/transport-adapter/upstream.go");
const requestSchema = JSON.parse(read("contracts/canonical-ir/request.schema.json"));
const eventSchema = JSON.parse(read("contracts/events/canonical-event.schema.json"));

function section(source, start, end) {
  const from = source.indexOf(start);
  assert.notEqual(from, -1, `missing source marker: ${start}`);
  const to = end ? source.indexOf(end, from + start.length) : source.length;
  assert.notEqual(to, -1, `missing source marker: ${end}`);
  return source.slice(from, to);
}

test("fixtures are valid JSON and cover AC-030 through AC-036", () => {
  const covered = new Set();
  for (const name of readdirSync(fixturesDir).filter((name) => name.endsWith(".json"))) {
    const fixture = JSON.parse(readFileSync(join(fixturesDir, name), "utf8"));
    for (const ac of fixture.ac || []) covered.add(ac);
  }
  for (let id = 30; id <= 36; id += 1) {
    const ac = `AC-${String(id).padStart(3, "0")}`;
    assert.ok(covered.has(ac), `${ac} has no fixture`);
  }
});

test("canonical contracts represent protocol blocks, JSON schema, and stream events", () => {
  const blockTypes = requestSchema.$defs.block.properties.type.enum;
  for (const type of ["text", "image", "tool_call", "tool_result"]) {
    assert.ok(blockTypes.includes(type), `canonical block type missing: ${type}`);
  }
  assert.ok(requestSchema.properties.response_format.properties.type.enum.includes("json_schema"));
  const eventTypes = eventSchema.properties.type.enum;
  for (const type of ["response.created", "content.delta", "tool_call.delta", "tool_call.completed", "usage.completed", "response.completed", "response.failed"]) {
    assert.ok(eventTypes.includes(type), `canonical event type missing: ${type}`);
  }
});

test("AC-030..034 ingress normalizers explicitly map text, image, tools, results, and JSON schema", () => {
  for (const marker of [
    "case \"input_image\"",
    "case \"image_url\"",
    "case \"image\"",
    "case \"function_call\"",
    "case \"function_call_output\"",
    "case \"tool_use\"",
    "case \"tool_result\"",
    "case \"json_schema\""
  ]) {
    assert.ok(normalize.includes(marker), `normalizer mapping missing: ${marker}`);
  }
  assert.ok(gatewayServer.includes("DisallowUnknownFields"), "strict decoder must reject unknown fields");
});

test("AC-033 transport preserves tool definitions, calls, and results", () => {
  for (const marker of ["canonical.BlockToolCall", "canonical.BlockToolResult", "tool.InputSchema", "ToolCallID: block.ToolCallID"]) {
    assert.ok(transportMap.includes(marker), `transport tool mapping missing: ${marker}`);
  }
});

test("AC-036 response_format is mapped exactly or explicitly rejected", () => {
  const mapsFormat = /ResponseFormat\s*:\s*request\.ResponseFormat/.test(transportMap) && /response_format/.test(transportTypes);
  const rejectsFormat = /if\s+request\.ResponseFormat\s*!=\s*nil[\s\S]{0,300}return\s+openAIRequest\{\},\s*fmt\.Errorf/.test(transportMap);
  assert.ok(mapsFormat || rejectsFormat, "transport silently drops canonical response_format/json_schema");
});

test("AC-034 selected transport has an image-capable path, not only a blanket fallback", () => {
  assert.match(transportMap, /case\s+canonical\.BlockImage\s*:/, "no image-capable transport mapping exists for a vision route");
  assert.match(transportTypes, /image_url|input_image|ImageURL/, "provider payload cannot represent image content");
});

test("AC-035 canonical validator requires response.created as the first event", () => {
  const validator = section(render, "func (v *eventValidator) validate", "func nonStreamPayload");
  const hasExplicitStartState = /started\s+bool/.test(render) || /lastSequence\s*==\s*-1[\s\S]{0,240}response\.created/.test(validator);
  assert.ok(hasExplicitStartState, "content/tool/usage events are accepted before response.created");
});

test("AC-032/035 Anthropic tool SSE emits start before delta", () => {
  const anthropic = section(render, "func (r *streamRenderer) renderAnthropic", "func (r *streamRenderer) toolIndex");
  const toolCase = section(anthropic, 'case "tool_call.delta":', 'case "tool_call.completed":');
  const existenceCheck = toolCase.indexOf("exists := r.toolIndexes");
  const allocation = toolCase.indexOf("r.toolIndex(event.ToolCallID)");
  assert.ok(existenceCheck >= 0 && allocation >= 0 && existenceCheck < allocation, "toolIndex inserts the id before the existence check, so content_block_start is skipped");
  assert.ok(toolCase.includes("content_block_start"));
});

test("AC-033/035 streamed tool calls retain identity and emit tool_call.completed", () => {
  const consume = section(upstream, "func consumeOpenAIStream", "func emitStreamCompletion");
  assert.ok(consume.includes('Type: "tool_call.completed"'), "stream never emits tool_call.completed");
  assert.match(consume, /map\[(?:int|string)\].*tool|toolCalls\s*:=/, "stream does not retain tool identity across index-only chunks");
});

test("AC-030 Responses SSE provides item/content lifecycle around text deltas", () => {
  const responses = section(render, "func (r *streamRenderer) renderResponses", "func (r *streamRenderer) renderChat");
  for (const event of ["response.output_item.added", "response.content_part.added", "response.output_text.delta", "response.output_text.done", "response.output_item.done", "response.completed"]) {
    assert.ok(responses.includes(event), `Responses SSE lifecycle event missing: ${event}`);
  }
});
