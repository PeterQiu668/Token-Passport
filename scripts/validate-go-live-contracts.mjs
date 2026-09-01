import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import { join } from "node:path";

const root = fileURLToPath(new URL("../", import.meta.url));

async function text(path) {
  return readFile(join(root, path), "utf8");
}

const internal = await text("contracts/openapi/internal.yaml");
for (const role of ["owner", "admin", "member", "platform_ops"]) {
  if (!internal.includes(role)) throw new Error(`internal identity contract is missing role: ${role}`);
}
for (const removedRole of ["auditor", "security_admin"]) {
  if (internal.includes(removedRole)) throw new Error(`removed production role remains in internal contract: ${removedRole}`);
}

const control = await text("contracts/openapi/control-plane-v1.yaml");
for (const path of [
  "/api/tenants:",
  "/api/tenants/{tenant_id}/invitations:",
  "/api/invitations/{token}/accept:",
  "/api/tenants/{tenant_id}/members/{user_id}:",
  "/api/mfa/totp/enroll:",
  "/api/mfa/totp/confirm:",
  "/api/mfa/challenges:",
  "/api/mfa/verify:",
  "/api/mfa/status:",
  "/internal/v1/web-sessions:",
  "/internal/v1/web-sessions/resolve:",
  "/internal/v1/web-sessions/revoke:",
]) {
  if (!control.includes(path)) throw new Error(`control-plane contract is missing path: ${path}`);
}
if (!control.includes("both session_token and csrf_token")) {
  throw new Error("control-plane contract does not require the CSRF/session binding");
}

const redis = await text("contracts/redis-go-live-keys.md");
for (const required of [
  "tp:{env}:session:v1:{session_digest}",
  "tp:{env}:session-version:v1:{tenant}:{user}",
  "tp:{env}:limit:v1:{tenant}:{scope}:{scope_digest}:{metric}:{window}",
]) {
  if (!redis.includes(required)) throw new Error(`Redis contract is missing key: ${required}`);
}

const allocations = await text("db/migrations/README.md");
for (const migration of ["0004", "0005", "0006", "0007", "0008"]) {
  if (!allocations.includes(`| ${migration} |`)) throw new Error(`migration allocation is missing: ${migration}`);
}

console.log("Validated go-live roles, control paths, Redis keys and migration allocations.");
