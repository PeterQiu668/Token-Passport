import { randomUUID } from "node:crypto";
import { stdin } from "node:process";
import { hashPassword, parseAuthUsers, WEB_ROLES } from "./auth.mjs";

function argument(name) {
  const index = process.argv.indexOf(`--${name}`);
  return index >= 0 ? process.argv[index + 1] : "";
}

async function readPassword() {
  const chunks = [];
  for await (const chunk of stdin) chunks.push(chunk);
  return Buffer.concat(chunks).toString("utf8").replace(/[\r\n]+$/, "");
}

const email = argument("email").trim().toLowerCase();
const role = argument("role");
const tenantID = argument("tenant-id").trim();
const displayName = argument("display-name").trim() || email;
const userID = argument("user-id").trim() || randomUUID();
if (!email.includes("@") || !WEB_ROLES.has(role) || !tenantID) {
  throw new Error("usage: password-on-stdin | node scripts/create-auth-user.mjs --email <email> --role <owner|admin|member|platform_ops> --tenant-id <id> [--user-id <id>] [--display-name <name>]");
}
const password = await readPassword();
const existing = parseAuthUsers(process.env.PASSPORT_WEB_AUTH_USERS_B64 || "");
if (existing.some((user) => user.email === email)) throw new Error("email already exists in PASSPORT_WEB_AUTH_USERS_B64");
const entry = { email, display_name: displayName, password_hash: hashPassword(password), tenant_id: tenantID, user_id: userID, role };
const output = [...existing, entry].map(({ email: userEmail, display_name, password_hash, tenant_id, user_id, role: userRole }) => ({
  email: userEmail, display_name, password_hash, tenant_id, user_id, role: userRole,
}));
console.log(`PASSPORT_WEB_AUTH_USERS_B64=${Buffer.from(JSON.stringify(output)).toString("base64")}`);
console.error(`Invite entry created: ${email} role=${role} tenant=${tenantID} user=${userID}`);
