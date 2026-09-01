import test from "node:test";
import assert from "node:assert/strict";
import {
  ControlWebSessionStore,
  WebSessionStore,
  csrfCookie,
  hashPassword,
  parseAuthUsers,
  parseCookies,
  requiresCSRF,
  sessionCookie,
  verifyPassword,
} from "./auth.mjs";

test("password hashes verify without retaining plaintext", () => {
  const encoded = hashPassword("correct-horse-battery-staple");
  assert.match(encoded, /^pbkdf2_sha256\$210000\$/);
  assert.equal(encoded.includes("correct-horse"), false);
  assert.equal(verifyPassword("correct-horse-battery-staple", encoded), true);
  assert.equal(verifyPassword("wrong-password", encoded), false);
});

test("invite parser accepts only the four production roles", () => {
  const base = {
    email: "owner@example.test",
    display_name: "Owner",
    password_hash: hashPassword("correct-horse-battery-staple"),
    tenant_id: "tenant-a",
    user_id: "user-a",
  };
  const encoded = Buffer.from(JSON.stringify([{ ...base, role: "owner" }])).toString("base64");
  assert.equal(parseAuthUsers(encoded)[0].role, "owner");
  const legacy = Buffer.from(JSON.stringify([{ ...base, role: "auditor" }])).toString("base64");
  assert.throws(() => parseAuthUsers(legacy), /invalid/);
});

test("server-side sessions expire and never store raw cookie keys", () => {
  let now = 1_000;
  const store = new WebSessionStore({ ttlMs: 500, now: () => now });
  const created = store.create({ tenant_id: "t", user_id: "u", role: "member" }, "control-secret");
  assert.equal(store.read(created.token)?.identity.user_id, "u");
  assert.equal([...store.sessions.keys()].includes(created.token), false);
  now = 1_500;
  assert.equal(store.read(created.token), null);
});

test("cookie and CSRF helpers enforce browser boundaries", () => {
  const cookie = sessionCookie("opaque-token", { secure: true, maxAge: 60 });
  assert.match(cookie, /HttpOnly/);
  assert.match(cookie, /SameSite=Lax/);
  assert.match(cookie, /Secure/);
  const csrf = csrfCookie("csrf-token", { secure: true, maxAge: 60 });
  assert.doesNotMatch(csrf, /HttpOnly/);
  assert.match(csrf, /SameSite=Strict/);
  assert.match(csrf, /Secure/);
  assert.equal(parseCookies("a=1; tp_session=opaque-token").get("tp_session"), "opaque-token");
  assert.equal(requiresCSRF("POST"), true);
  assert.equal(requiresCSRF("GET"), false);
});

test("control sessions keep opaque tokens in bounded JSON bodies and bind CSRF", async () => {
  const calls = [];
  const fetchImpl = async (url, init) => {
    calls.push({ url, body: JSON.parse(init.body) });
    if (url.endsWith("/internal/v1/web-sessions")) {
      return new Response(JSON.stringify({ session_token: "tpws_session", identity: { tenant_id: "t", user_id: "u", role: "owner" }, expires_at: "2026-09-01T00:00:00Z" }), { status: 201 });
    }
    if (url.endsWith("/resolve")) {
      return new Response(JSON.stringify({ identity: { tenant_id: "t", user_id: "u", role: "owner" }, control_token: "control-secret", expires_at: "2026-09-01T00:00:00Z" }), { status: 200 });
    }
    return new Response(null, { status: 204 });
  };
  const store = new ControlWebSessionStore({
    controlURL: "http://control.test",
    internalToken: "internal-secret",
    ttlSeconds: 3600,
    fetchImpl,
  });
  const created = await store.create({ tenant_id: "t", user_id: "u", role: "owner" }, "control-secret");
  const resolved = await store.read(created.token, created.session.csrfToken);
  await store.delete(created.token);

  assert.equal(resolved.controlToken, "control-secret");
  assert.equal(calls.length, 3);
  assert.equal(calls[1].url, "http://control.test/internal/v1/web-sessions/resolve");
  assert.equal(calls[2].url, "http://control.test/internal/v1/web-sessions/revoke");
  assert.equal(calls.some((call) => call.url.includes(created.token)), false);
  assert.equal(calls[1].body.session_token, created.token);
  assert.equal(calls[1].body.csrf_token, created.session.csrfToken);
});
