import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const controlURL = process.env.SECURITY_CONTROL_API_URL?.replace(/\/$/, "");
const transportURL = process.env.SECURITY_TRANSPORT_URL?.replace(/\/$/, "");
const internalToken = process.env.SECURITY_INTERNAL_TOKEN ?? "";
const projectRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../..");

async function request(baseURL, path, { method = "GET", bearer, internal, headers = {}, body } = {}) {
  const response = await fetch(`${baseURL}${path}`, {
    method,
    signal: AbortSignal.timeout(5000),
    headers: {
      ...(body === undefined ? {} : { "Content-Type": "application/json" }),
      ...(bearer ? { Authorization: `Bearer ${bearer}` } : {}),
      ...(internal ? { "X-Internal-Service-Token": internal } : {}),
      ...headers,
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await response.text();
  let json;
  try { json = text ? JSON.parse(text) : undefined; } catch { json = undefined; }
  return { status: response.status, text, json };
}

async function session(role) {
  const response = await request(controlURL, "/api/auth/session", { method: "POST", body: { role } });
  assert.equal(response.status, 201, `session for ${role}: ${response.text}`);
  return response.json;
}

test("AC-002~004/037~042/048 control API live smoke", { skip: !controlURL }, async () => {
  const roles = Object.fromEntries(await Promise.all(
    ["owner", "admin", "member", "platform_ops"].map(async (role) => [role, await session(role)]),
  ));
  const ownerToken = roles.owner.token;
  const memberToken = roles.member.token;
  const marker = `secqa_plaintext_${Date.now()}`;

  const createdKey = await request(controlURL, "/api/relay-keys", {
    method: "POST", bearer: ownerToken, body: { name: "security-smoke" },
  });
  assert.equal(createdKey.status, 201, createdKey.text);
  const relaySecret = createdKey.json.secret;
  assert.match(relaySecret, /^tp_live_/);
  assert.doesNotMatch(JSON.stringify(createdKey.json.relay_key), new RegExp(relaySecret));

  const listedKeys = await request(controlURL, "/api/relay-keys", { bearer: ownerToken });
  assert.equal(listedKeys.status, 200, listedKeys.text);
  assert.doesNotMatch(listedKeys.text, new RegExp(relaySecret));
  assert.doesNotMatch(listedKeys.text, /"digest"|"secret"/);

  const connection = await request(controlURL, "/api/passport/connections", {
    method: "POST", bearer: ownerToken,
    body: { provider_id: "mock-free", name: "security-smoke", credential: marker, authorization_scope: "member_owned", pooling_allowed: false },
  });
  assert.equal(connection.status, 201, connection.text);
  assert.doesNotMatch(connection.text, new RegExp(marker));
  assert.doesNotMatch(connection.text, /credential_ciphertext|credential_nonce/);
  const connectionID = connection.json.id;

  const crossUserVerify = await request(controlURL, `/api/passport/connections/${connectionID}/verify`, { method: "POST", bearer: memberToken });
  assert.ok([403, 404].includes(crossUserVerify.status), crossUserVerify.text);
  const crossUserDelete = await request(controlURL, `/api/passport/connections/${connectionID}`, { method: "DELETE", bearer: memberToken });
  assert.ok([403, 404].includes(crossUserDelete.status), crossUserDelete.text);

  const verified = await request(controlURL, `/api/passport/connections/${connectionID}/verify`, { method: "POST", bearer: ownerToken });
  assert.equal(verified.status, 200, verified.text);

  const pooled = await request(controlURL, "/api/passport/connections", {
    method: "POST", bearer: ownerToken,
    body: { provider_id: "mock-free", name: "pooled", credential: marker, authorization_scope: "member_owned", pooling_allowed: true },
  });
  assert.equal(pooled.status, 400, pooled.text);

  const consumer = await request(controlURL, "/api/passport/connections", {
    method: "POST", bearer: ownerToken,
    body: { provider_id: "mock-free", name: "consumer", credential: marker, authorization_scope: "personal_subscription", pooling_allowed: false },
  });
  assert.equal(consumer.status, 400, consumer.text);

  const providerAccess = { owner: 200, admin: 200, member: 403, platform_ops: 200 };
  for (const [role, expected] of Object.entries(providerAccess)) {
    const response = await request(controlURL, "/api/admin/providers", { bearer: roles[role].token });
    assert.equal(response.status, expected, `${role} provider admin status: ${response.text}`);
    if (expected === 200) {
      assert.equal(response.json.tenant_id, roles[role].identity.tenant_id);
      assert.ok(Array.isArray(response.json.data));
    }
    const crossTenant = await request(controlURL, "/api/admin/tenants?tenant_id=00000000-0000-4000-8000-999999999999", { bearer: roles[role].token });
    assert.equal(crossTenant.status, 403, `${role} crossed tenant boundary: ${crossTenant.text}`);
  }

  for (const path of ["/api/wallet", "/api/platform-pool", "/api/wallet/topup", "/api/platform-pool/credit"]) {
    for (const method of ["GET", "POST", "PUT", "DELETE"]) {
      const response = await request(controlURL, path, { method, bearer: ownerToken, body: method === "GET" ? undefined : { amount: 100 } });
      assert.ok(response.status >= 400, `${method} ${path} returned ${response.status}`);
    }
  }

  if (internalToken) {
    const owner = roles.owner.identity;
    const member = roles.member.identity;
    const receiptID = `req_secqa_${Date.now()}`;
    const receipt = {
      request_id: receiptID, tenant_id: owner.tenant_id, user_id: owner.user_id,
      status: "succeeded", model_alias: "free-quick", usage: {}, attempts: [], cost_microunits: 0,
      created_at: new Date().toISOString(),
    };
    const receiptWrite = await request(controlURL, "/internal/v1/receipts", {
      method: "POST", internal: internalToken,
      headers: { "X-Token-Passport-Tenant-ID": owner.tenant_id, "X-Token-Passport-User-ID": owner.user_id },
      body: receipt,
    });
    assert.equal(receiptWrite.status, 201, receiptWrite.text);
    assert.equal((await request(controlURL, `/api/receipts/${receiptID}`, { bearer: memberToken })).status, 404);
    assert.equal((await request(controlURL, `/api/receipts/${receiptID}`, { bearer: ownerToken })).status, 200);

    const forgedReceipt = { ...receipt, request_id: `${receiptID}_forged`, user_id: member.user_id };
    const forgedWrite = await request(controlURL, "/internal/v1/receipts", {
      method: "POST", internal: internalToken,
      headers: { "X-Token-Passport-Tenant-ID": owner.tenant_id, "X-Token-Passport-User-ID": owner.user_id },
      body: forgedReceipt,
    });
    assert.ok([401, 403].includes(forgedWrite.status), `SEC-002 reproduced: forged receipt accepted with ${forgedWrite.status}`);

    const grant = await request(controlURL, "/internal/v1/credential-grants", {
      method: "POST", internal: internalToken,
      body: {
        tenant_id: owner.tenant_id, user_id: owner.user_id, request_id: `req_grant_${Date.now()}`,
        connection_id: connectionID, provider_id: "mock-free", model: "mock-free-chat",
        target_host: "mock-provider:8090", ttl_seconds: 30,
      },
    });
    assert.ok([401, 403].includes(grant.status), `SEC-001 reproduced: ownerless grant accepted with ${grant.status}`);
  }

  const revoked = await request(controlURL, `/api/relay-keys/${createdKey.json.relay_key.id}`, { method: "DELETE", bearer: ownerToken });
  assert.equal(revoked.status, 204, revoked.text);
  if (internalToken) {
    const auth = await request(controlURL, "/internal/v1/authenticate", { method: "POST", internal: internalToken, body: { relay_key: relaySecret } });
    assert.equal(auth.status, 401, auth.text);
  }
});

test("AC-040 transport rejects internal and metadata targets before grant consumption", { skip: !transportURL }, async () => {
  const fixture = JSON.parse(await readFile(resolve(projectRoot, "contracts/fixtures/canonical-text.json"), "utf8"));
  const dispatch = (targetURL) => ({
    request: { ...fixture, request_id: `req_ssrf_${Date.now()}` },
    route: {
      route_id: "route_ssrf", provider_id: "mock-free", connection_id: "conn_ssrf",
      model: "mock-free-chat", target_url: targetURL, credential_grant: "tpg_invalid",
      reservation_id: "res_ssrf", reservation_amount: 1,
    },
  });

  const unauthorized = await request(transportURL, "/internal/v1/dispatch", { method: "POST", internal: "wrong-token", body: dispatch("https://example.com/v1") });
  assert.equal(unauthorized.status, 401, unauthorized.text);

  assert.ok(internalToken, "SECURITY_INTERNAL_TOKEN is required for transport SSRF smoke");
  for (const target of [
    "http://127.0.0.1/admin", "http://169.254.169.254/latest/meta-data",
    "https://metadata.google.internal/computeMetadata/v1", "https://example.com/v1?next=http://127.0.0.1",
  ]) {
    const response = await request(transportURL, "/internal/v1/dispatch", { method: "POST", internal: internalToken, body: dispatch(target) });
    assert.equal(response.status, 403, `${target}: ${response.status} ${response.text}`);
  }
});
