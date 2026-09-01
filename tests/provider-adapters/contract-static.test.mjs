import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import test from "node:test";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const contractDir = join(root, "contracts/provider-adapters");
const fixtureDir = join(root, "tests/provider-adapters/fixtures");

function readJSON(path) {
  return JSON.parse(readFileSync(path, "utf8"));
}

test("provider adapter schemas and JSON fixtures are parseable", () => {
  const route = readJSON(join(contractDir, "route.schema.json"));
  const metadata = readJSON(join(contractDir, "provider-metadata.schema.json"));
  assert.deepEqual(route.properties.adapter.enum, ["openai_compatible", "anthropic_messages"]);
  assert.equal(metadata.properties.attempts.maximum, 3);

  for (const name of readdirSync(fixtureDir).filter((value) => value.endsWith(".json"))) {
    assert.doesNotThrow(() => readJSON(join(fixtureDir, name)), name);
  }
});

test("real provider status remains truthfully blocked without BYOK", () => {
  const status = readJSON(join(root, "tests/provider-adapters/live-status.json"));
  assert.equal(status.status, "BLOCKED");
  assert.equal(status.reason_code, "REAL_PROVIDER_BYOK_NOT_PROVIDED");
  assert.ok(status.providers.every((provider) =>
    provider.live_nonstream === "BLOCKED" &&
    provider.live_stream === "BLOCKED" &&
    provider.live_tool_call === "BLOCKED"
  ));
});

test("transport source contains only the two approved adapter families", () => {
  const sourceDir = join(root, "services/transport-adapter");
  const source = readdirSync(sourceDir)
    .filter((name) => name.endsWith(".go"))
    .map((name) => readFileSync(join(sourceDir, name), "utf8"))
    .join("\n");
  assert.match(source, /adapterOpenAICompatible\s*=\s*"openai_compatible"/);
  assert.match(source, /adapterAnthropicMessages\s*=\s*"anthropic_messages"/);
  assert.doesNotMatch(source, /shared[_ -]?subscription|pooling_allowed\s*[:=]\s*true|free[_ -]?quota[_ -]?bypass/i);
});
