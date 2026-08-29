import { readFile, readdir } from "node:fs/promises";
import { extname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../", import.meta.url));
const excluded = new Set([
  ".cache",
  ".git",
  ".tools",
  ".venv",
  "coverage",
  "dist",
  "node_modules",
  "previews",
  "vendor",
]);
const binary = new Set([".png", ".jpg", ".jpeg", ".gif", ".webp", ".ico", ".pdf", ".zip", ".gz", ".exe"]);
const patterns = [
  /sk-[A-Za-z0-9_-]{20,}/g,
  /sk-ant-[A-Za-z0-9_-]{20,}/g,
  /gsk_[A-Za-z0-9]{20,}/g,
  /AIza[0-9A-Za-z_-]{30,}/g,
  /Bearer\s+[A-Za-z0-9._~-]{24,}/g,
];

const findings = [];
async function scan(directory) {
  for (const entry of await readdir(directory, { withFileTypes: true })) {
    if (entry.isDirectory() && excluded.has(entry.name)) continue;
    const path = join(directory, entry.name);
    if (entry.isDirectory()) {
      await scan(path);
      continue;
    }
    if (binary.has(extname(entry.name).toLowerCase())) continue;
    let text;
    try { text = await readFile(path, "utf8"); } catch { continue; }
    patterns.forEach((pattern) => {
      pattern.lastIndex = 0;
      if (pattern.test(text)) findings.push(`${path}: ${pattern}`);
    });
  }
}

await scan(root);
if (findings.length) {
  console.error(findings.join("\n"));
  process.exit(1);
}
console.log("Secret scan passed: no provider-like credentials found.");
