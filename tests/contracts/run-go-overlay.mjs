import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { spawnSync } from "node:child_process";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "../..");
const temp = mkdtempSync(join(tmpdir(), "token-passport-contracts-"));

const suites = [
  {
    name: "gateway",
    package: "./services/gateway/internal/gateway",
    virtual: join(root, "services/gateway/internal/gateway/protocol_contract_overlay_test.go"),
    backing: join(here, "gateway_protocol_overlay.gotest")
  },
  {
    name: "transport",
    package: "./services/transport-adapter",
    virtual: join(root, "services/transport-adapter/protocol_contract_overlay_test.go"),
    backing: join(here, "transport_protocol_overlay.gotest")
  }
];

try {
  const version = spawnSync("go", ["version"], { cwd: root, encoding: "utf8", shell: false });
  if (version.error?.code === "ENOENT") {
    console.error("Go is not available on PATH; overlay contract tests were not executed.");
    process.exitCode = 2;
  } else if (version.status !== 0) {
    process.stderr.write(version.stderr || "Unable to execute go version.\n");
    process.exitCode = version.status || 2;
  } else {
    process.stdout.write(version.stdout);
    for (const suite of suites) {
      const overlay = join(temp, `${suite.name}.overlay.json`);
      writeFileSync(overlay, JSON.stringify({ Replace: { [suite.virtual]: suite.backing } }, null, 2));
      const result = spawnSync("go", ["test", "-count=1", "-overlay", overlay, suite.package], {
        cwd: root,
        encoding: "utf8",
        shell: false
      });
      process.stdout.write(result.stdout || "");
      process.stderr.write(result.stderr || "");
      if (result.status !== 0) {
        process.exitCode = result.status || 1;
        break;
      }
    }
  }
} finally {
  rmSync(temp, { recursive: true, force: true });
}
