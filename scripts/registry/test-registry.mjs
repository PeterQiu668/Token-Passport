import { spawnSync } from "node:child_process";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const validator = path.join(here, "validate-registry.mjs");
const valid = spawnSync(process.execPath, [validator], { encoding: "utf8" });
if (valid.status !== 0) throw new Error(valid.stderr || valid.stdout);
console.log(valid.stdout.trim());
console.log("Registry smoke test passed.");
