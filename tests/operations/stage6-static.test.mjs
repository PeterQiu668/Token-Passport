import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, '..', '..');
const read = (relative) => fs.readFileSync(path.join(root, relative), 'utf8');
const exists = (relative) => fs.existsSync(path.join(root, relative));

const requiredFiles = [
  'observability/SLO.md',
  'observability/TELEMETRY_POLICY.md',
  'observability/METRICS_AND_ALERTS.md',
  'observability/otel-collector.yaml',
  'observability/prometheus.yaml',
  'observability/prometheus-alerts.yaml',
  'observability/runbooks/INCIDENT_RESPONSE.md',
  'observability/runbooks/COMMUNICATIONS.md',
  'observability/runbooks/EVIDENCE_PRESERVATION.md',
  'observability/runbooks/ROLLBACK.md',
  'deploy/edge/waf-policy.template.yaml',
  'scripts/ops/p1-tabletop.ps1',
  'scripts/ops/rollback-drill.ps1'
];

for (const file of requiredFiles) assert.ok(exists(file), `missing ${file}`);

const otel = read('observability/otel-collector.yaml');
for (const token of ['receivers:', 'processors:', 'exporters:', 'service:', 'traces:', 'metrics:', 'logs:', 'attributes/redact:', 'filter/reject_sensitive_log_bodies:', 'prometheus:']) {
  assert.match(otel, new RegExp(token.replace('/', '\\/')), `OTel missing ${token}`);
}
for (const key of ['authorization', 'cookie', 'set-cookie', 'http.request.body', 'http.response.body', 'url.query', 'db.statement', 'passport.prompt', 'passport.response', 'passport.tool_arguments', 'passport.relay_key', 'passport.provider_credential', 'passport.mfa_secret', 'passport.recovery_code']) {
  assert.match(otel.toLowerCase(), new RegExp(key.replaceAll('.', '\\.')), `OTel redaction missing ${key}`);
}
assert.doesNotMatch(otel, /\t/, 'OTel YAML contains tabs');

const prometheus = read('observability/prometheus.yaml');
for (const token of ['global:', 'scrape_interval:', 'evaluation_interval:', 'rule_files:', 'scrape_configs:', 'otel-collector:8889']) assert.match(prometheus, new RegExp(token));
assert.doesNotMatch(prometheus, /\t/, 'Prometheus YAML contains tabs');

const alerts = read('observability/prometheus-alerts.yaml');
const alertBlocks = alerts.split(/^\s{6}- alert:\s*/m).slice(1).map((part) => {
  const newline = part.indexOf('\n');
  return [part.slice(0, newline).trim(), part.slice(newline)];
});
assert.ok(alertBlocks.length >= 8, `expected at least 8 alerts, found ${alertBlocks.length}`);
for (const [name, block] of alertBlocks) {
  for (const field of ['expr:', 'for:', 'severity:', 'owner:', 'slo:', 'summary:', 'impact:', 'runbook:']) {
    assert.match(block, new RegExp(field), `${name} missing ${field}`);
  }
  const runbook = block.match(/runbook:\s*([^\s,}]+)/)?.[1];
  assert.ok(runbook && exists(runbook), `${name} runbook does not exist`);
}

const metrics = read('observability/METRICS_AND_ALERTS.md');
for (const metric of ['passport_http_requests_total', 'passport_gateway_overhead_seconds', 'passport_provider_attempts_total', 'passport_sse_active', 'passport_rate_limit_rejections_total', 'passport_circuit_state', 'passport_db_pool_connections', 'passport_redis_operations_total', 'passport_quota_mismatch_total', 'passport_credential_decrypt_failures_total', 'passport_security_events_total']) {
  assert.match(metrics, new RegExp(metric), `metric inventory missing ${metric}`);
}

const slo = read('observability/SLO.md');
for (const phrase of ['Beta SLO', 'General Availability SLO', 'Passport-owned availability', 'Provider availability', 'NOT active', 'No SLO is claimed from static configuration alone']) assert.ok(slo.includes(phrase), `SLO missing ${phrase}`);

const waf = read('deploy/edge/waf-policy.template.yaml');
for (const token of ['owaspCoreRuleSet: true', 'botManagement: true', 'ipReputation: true', 'block-secret-and-vcs-probes', 'block-path-traversal', 'reject-oversized-api-body', 'auth-brute-force-ip', 'api-edge-rate-limit', 'bypassByUserAgent: false', 'includeBody: false', 'includeQueryString: false']) assert.ok(waf.includes(token), `WAF missing ${token}`);

const combined = requiredFiles.map(read).join('\n');
const secretPatterns = [
  /-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----/,
  /\bAKIA[0-9A-Z]{16}\b/,
  /\bsk-[A-Za-z0-9_-]{20,}\b/,
  /\bgh[pousr]_[A-Za-z0-9]{30,}\b/,
  /https?:\/\/[^\s/]+\.[A-Za-z]{2,}/
];
for (const pattern of secretPatterns) assert.doesNotMatch(combined, pattern, `forbidden secret/domain pattern ${pattern}`);

console.log(JSON.stringify({ status: 'PASS', checks: 7, alerts: alertBlocks.length, files: requiredFiles.length }));
