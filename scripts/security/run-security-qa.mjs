import { spawnSync } from "node:child_process";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const projectRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const tests = [
  resolve(projectRoot, "tests/security/security-contract.test.mjs"),
  resolve(projectRoot, "tests/security/live-security-smoke.mjs"),
];

const result = spawnSync(process.execPath, ["--test", ...tests], {
  cwd: projectRoot,
  env: process.env,
  stdio: "inherit",
});

if (!process.env.SECURITY_CONTROL_API_URL) {
  console.log("SECURITY LIVE SMOKE: skipped (set SECURITY_CONTROL_API_URL to enable)");
}
if (!process.env.SECURITY_TRANSPORT_URL) {
  console.log("TRANSPORT SSRF SMOKE: skipped (set SECURITY_TRANSPORT_URL to enable)");
}

process.exitCode = result.status ?? 1;
