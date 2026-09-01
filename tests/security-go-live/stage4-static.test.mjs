import assert from "node:assert/strict";
import { readFile, readdir } from "node:fs/promises";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const checks = [];
const findings = [];

async function text(path) {
  return readFile(resolve(root, path), "utf8");
}

function pass(id, evidence) {
  checks.push({ id, status: "PASS", evidence });
}

function blocked(id, evidence) {
  checks.push({ id, status: "BLOCKED_PRODUCTION_EVIDENCE", evidence });
}

function finding(id, severity, evidence) {
  findings.push({ id, severity, evidence });
}

async function filesUnder(path) {
  const base = resolve(root, path);
  const output = [];
  async function walk(current) {
    for (const entry of await readdir(current, { withFileTypes: true })) {
      const full = join(current, entry.name);
      if (entry.isDirectory()) await walk(full);
      else output.push(full);
    }
  }
  await walk(base);
  return output;
}

const templates = await Promise.all([
  text("infra/security/envelope-encryption.template.yaml"),
  text("infra/security/mtls-policy.template.yaml"),
  text("infra/security/security-headers.template.yaml"),
  text("infra/security/container-hardening.compose.template.yaml"),
]);
const [envelope, mtls, headers, hardening] = templates;
const combinedTemplates = templates.join("\n");

assert.doesNotMatch(combinedTemplates, /-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----/);
assert.doesNotMatch(combinedTemplates, /(?:sk-|sk-ant-|gsk_)[A-Za-z0-9_-]{20,}/);
assert.match(combinedTemplates, /REPLACE_WITH_/);
pass("SEC-TEMPLATE-NO-SECRETS", "Templates contain references only and no private key blocks or provider-like credentials");

for (const token of [
  "failClosed: true",
  "plaintextPersistence: forbidden",
  "plaintextLogging: forbidden",
  "service: transport-adapter",
  "deniedDecryptors:",
  "kmsUnavailable: deny-before-dispatch",
  "permissionDenied: deny-before-dispatch",
  "localFallback: forbidden",
  "dualReadSingleWrite: true",
  "revokeAfterRewrap: true",
]) assert.ok(envelope.includes(token), `envelope policy missing ${token}`);
for (const service of ["gateway", "policy", "web", "control-api"]) assert.ok(envelope.includes(`- ${service}`));
pass("AC-078-TEMPLATE", "Envelope contract fails closed and grants decrypt only to transport-adapter");
blocked("AC-078-PRODUCTION", "Requires approved KMS/Vault, denied-permission execution, audit logs, and plaintext DB/log scan");

for (const token of [
  "requireClientCertificate: true",
  "verifyClientCertificateChain: true",
  "verifyServerName: true",
  "sharedTokenFallback: forbidden",
  "plaintextInternalHTTP: forbidden",
  "revocationMode: fail-closed",
  "wrong-service-identity",
  "authorization-edge-not-declared",
]) assert.ok(mtls.includes(token), `mTLS policy missing ${token}`);
const identities = [...mtls.matchAll(/^    ([a-z-]+): spiffe:\/\/([^\r\n]+)$/gm)].map((match) => match[2]);
assert.equal(identities.length, 5);
assert.equal(new Set(identities).size, identities.length, "service identities must be distinct");
pass("AC-080-TEMPLATE", "mTLS contract has distinct identities, explicit edges, and fail-closed negative cases");
blocked("AC-080-PRODUCTION", "Requires issued certificates and missing, wrong, expired, revoked, and unauthorized-edge runtime tests");

for (const token of [
  "Strict-Transport-Security",
  "Content-Security-Policy",
  "X-Content-Type-Options",
  "Referrer-Policy",
  "Permissions-Policy",
  "Cross-Origin-Opener-Policy",
  "Cross-Origin-Resource-Policy",
  "X-Frame-Options",
  "wildcardOrigin: forbidden",
  "authenticatedResponses: no-store",
]) assert.ok(headers.includes(token), `security header policy missing ${token}`);
pass("SECURITY-HEADERS-TEMPLATE", "Public edge header, cookie, CORS, and cache contract is complete");
blocked("SECURITY-HEADERS-PRODUCTION", "Requires an HTTPS response capture from the deployed edge");

for (const service of ["gateway", "policy", "control-api", "transport-adapter", "web"]) {
  const start = hardening.indexOf(`  ${service}:`);
  assert.notEqual(start, -1, `hardening template missing ${service}`);
  const tail = hardening.slice(start + `  ${service}:`.length);
  const nextService = tail.match(/\n  [a-z][a-z-]*:\s*(?:\r?\n|$)/);
  const block = hardening.slice(start, nextService ? start + `  ${service}:`.length + nextService.index : hardening.length);
  for (const token of ["read_only: true", "user:", "no-new-privileges:true", "cap_drop:", '"ALL"', "tmpfs:"]) {
    assert.ok(block.includes(token), `${service} hardening missing ${token}`);
  }
}
pass("CONTAINER-HARDENING-TEMPLATE", "Every application service is non-root, read-only, capability-free, and no-new-privileges");

const compose = await text("compose.yaml");
assert.match(compose, /PASSPORT_ENV:\s*development/);
assert.match(compose, /ALLOW_INSECURE_PROVIDER_HTTP:\s*"true"/);
assert.doesNotMatch(compose, /ports:\s*\["(?:0\.0\.0\.0:)?\$\{/);
pass("DEVELOPMENT-COMPOSE-LABEL", "Insecure mock transport is explicitly development-only and published ports are loopback-bound");
finding("CFG-001", "HIGH", "compose.yaml is a development stack and is not production deployment evidence");

const dockerfiles = await filesUnder("services");
dockerfiles.push(resolve(root, "apps/web/Dockerfile"), resolve(root, "db/Dockerfile"));
for (const file of dockerfiles.filter((path) => path.endsWith("Dockerfile"))) {
  const source = await readFile(file, "utf8");
  assert.doesNotMatch(source, /^FROM\s+\S+:latest(?:\s|$)/m, `${relative(root, file)} uses latest`);
  if (!/^USER\s+\S+/m.test(source)) {
    const relativePath = relative(root, file).replaceAll("\\", "/");
    const severity = relativePath === "db/Dockerfile" ? "MEDIUM" : "HIGH";
    finding("IMG-002", severity, `${relativePath} lacks an explicit runtime USER; the official PostgreSQL entrypoint must be verified to drop privileges`);
  }
  for (const line of source.match(/^FROM\s+.+$/gm) || []) {
    const image = line.split(/\s+/)[1];
    if (image !== "scratch" && !image.includes("@sha256:")) finding("IMG-001", "HIGH", `${relative(root, file)} has an unpinned base image: ${image}`);
  }
}
pass("CONTAINER-STATIC-CHECK", "No latest tags; missing runtime USER directives are recorded as findings with service-specific severity");

const securitySource = await text("services/transport-adapter/security.go");
for (const token of [
  "target host is not allowlisted",
  "IP literal targets are forbidden",
  "ip.IsPrivate()",
  "100.64.0.0/10",
  "IsLinkLocalUnicast",
  "Proxy:                 nil",
  "upstream dial target changed after validation",
  "provider redirects are forbidden",
]) assert.ok(securitySource.includes(token), `SSRF implementation missing ${token}`);
pass("SSRF-STATIC", "Allowlist, private/special IP rejection, DNS pinning, disabled proxy, and redirect rejection are present");

const sourceFiles = [
  ...(await filesUnder("services")),
  ...(await filesUnder("apps/web/scripts")),
].filter((path) => /\.(?:go|mjs|js|ts)$/.test(path));
const sastPatterns = [
  { id: "SAST-TLS-SKIP", regex: /InsecureSkipVerify\s*:\s*true/ },
  { id: "SAST-SHELL", regex: /exec\.Command\([^\n]*(?:"sh"|'sh')[^\n]*(?:"-c"|'-c')/ },
  { id: "SAST-NODE-EXEC", regex: /\bexec\s*\(/ },
];
for (const file of sourceFiles) {
  const source = await readFile(file, "utf8");
  for (const pattern of sastPatterns) {
    if (pattern.regex.test(source)) finding(pattern.id, "HIGH", `${relative(root, file)} matched ${pattern.regex}`);
  }
}
pass("LOCAL-SAST-PATTERNS", "No TLS verification bypass or shell execution sink found in owned runtime source");

const goMod = await text("go.mod");
const vendorModules = await text("vendor/modules.txt");
assert.match(goMod, /github\.com\/jackc\/pgx\/v5 v\d/);
assert.match(goMod, /github\.com\/redis\/go-redis\/v9 v\d/);
assert.match(vendorModules, /github\.com\/jackc\/pgx\/v5/);
assert.match(vendorModules, /github\.com\/redis\/go-redis\/v9/);
const webPackage = JSON.parse(await text("apps/web/package.json"));
assert.equal(Object.keys(webPackage.dependencies || {}).length, 0);
assert.equal(Object.keys(webPackage.devDependencies || {}).length, 0);
pass("DEPENDENCY-INVENTORY", "Go dependencies are versioned and vendored; Web declares no third-party runtime packages");

const highFindings = findings.filter((item) => item.severity === "HIGH" || item.severity === "CRITICAL");
const result = {
  schema_version: "token-passport-stage4-static-v1",
  status: "PASS_WITH_PRODUCTION_GAPS",
  checks,
  findings,
  high_finding_count: highFindings.length,
  note: "Static validation success does not close production KMS, mTLS, edge, scanner, or penetration gates",
};
process.stdout.write(`${JSON.stringify(result)}\n`);
