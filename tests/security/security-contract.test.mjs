import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const projectRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../..");

async function source(relativePath) {
  return readFile(resolve(projectRoot, relativePath), "utf8");
}

function functionBody(text, name, nextName) {
  const start = text.indexOf(`func ${name}`);
  assert.notEqual(start, -1, `missing ${name}`);
  const end = nextName ? text.indexOf(`func ${nextName}`, start + 1) : text.length;
  assert.notEqual(end, -1, `missing ${nextName}`);
  return text.slice(start, end);
}

test("AC-002/038: credentials use AES-GCM with owner-bound AAD and hidden storage fields", async () => {
  const crypto = await source("services/control-api/crypto.go");
  const store = await source("services/control-api/store.go");
  const types = await source("services/control-api/types.go");

  assert.match(crypto, /aes\.NewCipher\(b\.key\)/);
  assert.match(crypto, /cipher\.NewGCM\(block\)/);
  assert.match(crypto, /tenant=.*user=.*connection=.*key_version=/s);
  assert.match(store, /credentialAAD\(actor\.TenantID, actor\.UserID, id, s\.box\.version\)/);
  assert.match(store, /credentialAAD\(connection\.TenantID, connection\.UserID, connection\.ID, connection\.CredentialKeyVersion\)/);
  assert.match(types, /CredentialCiphertext\s+\[\]byte\s+`json:"-"`/);
  assert.match(types, /CredentialNonce\s+\[\]byte\s+`json:"-"`/);
});

test("AC-003/004: public connection and receipt reads are scoped to tenant and user", async () => {
  const store = await source("services/control-api/store.go");

  assert.match(store, /record\.TenantID == actor\.TenantID && record\.UserID == actor\.UserID/);
  assert.match(store, /receipt\.TenantID != actor\.TenantID \|\| receipt\.UserID != actor\.UserID/);
  assert.match(store, /receipt\.TenantID == actor\.TenantID && receipt\.UserID == actor\.UserID/);
  assert.match(store, /record\.TenantID != actor\.TenantID \|\| record\.UserID != actor\.UserID/);
});

test("AC-003/039: grant issuance binds the authenticated internal owner to the request body", async () => {
  const server = await source("services/control-api/server.go");
  const body = functionBody(server, "(s *Server) issueGrant", "(s *Server) consumeGrant");

  assert.match(body, /internalOwner\(r\)/, "SEC-001: issueGrant accepts only the shared token and never authenticates owner headers");
  assert.match(body, /TenantID.*UserID/s, "SEC-001: owner headers must be compared with GrantBinding");
});

test("AC-004: receipt ingestion binds the authenticated internal owner to receipt ownership", async () => {
  const server = await source("services/control-api/server.go");
  const body = functionBody(server, "(s *Server) putReceipt", "(s *Server) actor");

  assert.match(body, /internalOwner\(r\)/, "SEC-002: putReceipt accepts an arbitrary tenant/user body under the shared token");
  assert.match(body, /receipt\.TenantID.*receipt\.UserID/s, "SEC-002: receipt owner must equal authenticated owner headers");
});

test("AC-037: Relay Keys are HMAC-indexed and plaintext is returned only at creation", async () => {
  const crypto = await source("services/control-api/crypto.go");
  const store = await source("services/control-api/store.go");
  const types = await source("services/control-api/types.go");
  const server = await source("services/control-api/server.go");

  assert.match(crypto, /hmac\.New\(sha256\.New, pepper\)/);
  assert.match(store, /domainDigest\(s\.pepper, "relay", plaintext\)/);
  assert.match(store, /relayByDigest\s+map\[string\]string/);
  assert.match(types, /Digest\s+\[\]byte\s+`json:"-"`/);
  assert.match(functionBody(server, "(s *Server) createRelayKey", "(s *Server) listRelayKeys"), /"secret": secret/);
  assert.doesNotMatch(functionBody(server, "(s *Server) listRelayKeys", "(s *Server) revokeRelayKey"), /secret/);
});

test("AC-039: grants are complete, short-lived, one-time, and burned before binding checks", async () => {
  const store = await source("services/control-api/store.go");
  const grants = await source("services/transport-adapter/grants.go");

  assert.match(store, /ttl <= 0 \|\| ttl > 30\*time\.Second/);
  const consume = functionBody(store, "(s *MemoryStore) ConsumeCredentialGrant", "(s *MemoryStore) decryptConnectionLocked");
  assert.ok(consume.indexOf("delete(s.grants, key)") < consume.indexOf("grant.Binding != binding"));
  assert.match(consume, /grant\.Binding != binding/);
  assert.match(grants, /consumed\.Binding != expected/);
  assert.match(grants, /TenantID.*UserID.*RequestID.*ConnectionID.*ProviderID.*Model.*TargetHost/s);
});

test("AC-040: transport applies exact allowlist, IP filtering, DNS pinning, and no redirects", async () => {
  const security = await source("services/transport-adapter/security.go");

  assert.match(security, /strings\.ContainsAny\(raw, "\/\?#@\*"\)/);
  assert.match(security, /target host is not allowlisted/);
  assert.match(security, /IP literal targets are forbidden/);
  assert.match(security, /parsed\.User != nil \|\| parsed\.Fragment != "" \|\| parsed\.RawQuery != ""/);
  assert.match(security, /ip\.IsPrivate\(\)/);
  assert.match(security, /100\.64\.0\.0\/10/);
  assert.match(security, /169\.254|IsLinkLocalUnicast/);
  assert.match(security, /transport\.DialContext/);
  assert.match(security, /upstream dial target changed after validation/);
  assert.match(security, /Proxy:\s+nil/);
  assert.match(security, /provider redirects are forbidden/);
});

test("AC-041: four-role checks and object ownership are enforced server-side", async () => {
  const [store, types, admin] = await Promise.all([
    source("services/control-api/store.go"),
    source("services/control-api/types.go"),
    source("services/control-api/admin.go"),
  ]);

  assert.match(store, /role == RoleOwner || role == RoleAdmin || role == RoleMember/);
  assert.doesNotMatch(types, /RoleAuditor|RoleSecurityAdmin/);
  assert.match(admin, /RolePlatformOps/);
  assert.match(store, /record.TenantID != actor.TenantID || record.UserID != actor.UserID/);
  assert.match(store, /return errNotFound/);
});

test("AC-042: ordinary policy evaluation rejects personal subscriptions and pooled credentials", async () => {
  const policy = await source("services/policy/evaluate.go");

  assert.match(policy, /CredentialPersonalSubscription \|\| c\.Pooled \|\| c\.PoolingAllowed/);
  assert.match(policy, /ReasonPoolingForbidden/);
});

test("AC-003/042: stream-locked policy paths still run tenant and pooling rejection", async () => {
  const policy = await source("services/policy/evaluate.go");
  const lockStart = policy.indexOf("if requirement.StreamLocked");
  const lockEnd = policy.indexOf("excluded :=", lockStart);
  const lockBranch = policy.slice(lockStart, lockEnd);

  assert.match(lockBranch, /reject\(/, "SEC-003: stream_locked selects by candidate ID before tenant/subscription checks");
});

test("AC-003/041: route locks are tenant and user scoped", async () => {
  const policyServer = await source("services/policy/cmd/policy/main.go");
  const lockRoute = functionBody(policyServer, "(s *server) lockRoute", "requirement");

  assert.match(lockRoute, /TenantID.*UserID/s, "SEC-004: route locks are keyed only by request_id under a shared token");
});

test("AC-048: wallet and platform pool are fail-closed with no mutation route", async () => {
  const server = await source("services/control-api/server.go");
  const store = await source("services/control-api/store.go");
  const env = await source(".env.example");

  assert.match(server, /case isDisabledFinancialPath\(path\):/);
  const disabledPaths = functionBody(server, "isDisabledFinancialPath", "(s *Server) adminRoute");
  assert.match(disabledPaths, /"\/api\/wallet"/);
  assert.match(disabledPaths, /"\/api\/recharge"/);
  assert.match(disabledPaths, /"\/api\/platform-pool"/);
  assert.match(disabledPaths, /path == prefix \|\| strings\.HasPrefix\(path, prefix\+"\/"\)/);
  assert.match(functionBody(server, "(s *Server) disabled", "(s *Server) internalAuthenticate"), /http\.StatusNotImplemented/);
  assert.doesNotMatch(store, /TopUp|CreditWallet|SetBalance|AddBalance/);
  assert.match(env, /PASSPORT_ENABLE_PLATFORM_POOL=false/);
  assert.match(env, /PASSPORT_ENABLE_WALLET=false/);
});
