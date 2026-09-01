import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";

const [main, client, css] = await Promise.all([
  readFile(new URL("../src/main.ts", import.meta.url), "utf8"),
  readFile(new URL("../src/api/client.ts", import.meta.url), "utf8"),
  readFile(new URL("../src/styles.css", import.meta.url), "utf8"),
]);

for (const path of [
  'request("/api/tenants")',
  'tenantPath(tenantId, "/members")',
  'tenantPath(tenantId, "/invitations")',
]) assert.ok(client.includes(path), "missing real tenant BFF path: " + path);

for (const contract of [
  "API 返回空成员集合",
  "API 返回空租户集合",
  "最后 Owner · 受保护",
  "MFA 门禁未满足",
  'data-member-action="edit"',
  'data-invitation-action="revoke"',
  'id="tenantSettingsForm"',
]) assert.ok(main.includes(contract), "missing tenant UI contract: " + contract);

assert.ok(main.includes('"team", "tenants", "channels"'), "admin navigation must expose tenant management");
assert.ok(!main.includes("memberFixtures"), "team UI must not import static member success data");
assert.ok(!main.includes("林先生") && !main.includes("Smoke Team"), "team UI contains hard-coded success identity");
assert.ok(css.includes(".identity-summary") && css.includes(".identity-table"));
assert.ok(css.includes("@media(max-width:720px)") && css.includes("overflow-x:auto"));

assert.ok(main.includes('id="openCopilotMobile"') && css.includes(".copilot-launcher{display:none}"), "mobile Copilot control must stay in the top bar");
console.log("Tenant UI static contract passed.");
