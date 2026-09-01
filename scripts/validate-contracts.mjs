import { readFile, readdir } from "node:fs/promises";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../", import.meta.url));

async function jsonFiles(dir) {
  const out = [];
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) out.push(...await jsonFiles(path));
    else if (entry.name.endsWith(".json")) out.push(path);
  }
  return out;
}

const contractsDir = join(root, "contracts");
const files = (await jsonFiles(contractsDir)).filter((file) => file.endsWith(".schema.json"));
for (const file of files) {
  const value = JSON.parse(await readFile(file, "utf8"));
  if (!value.$schema || !value.$id || !value.title) {
    throw new Error(`Schema metadata missing: ${file}`);
  }
}

console.log(`Validated ${files.length} JSON contract schemas.`);

const fixtureDir = join(contractsDir, "fixtures");
for (const fixture of await jsonFiles(fixtureDir)) {
  const value = JSON.parse(await readFile(fixture, "utf8"));
  if (value.policy?.free_only !== true || value.policy?.max_cost_microunits !== 0 || value.policy?.compatibility_mode !== "strict") {
    throw new Error(`Release 0 fixture violates the cost/compatibility contract: ${fixture}`);
  }
}
console.log("Validated Release 0 fixture invariants.");

await import("./validate-go-live-contracts.mjs");
