import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import {
  assertStatusVocabulary,
  checkPrivacyPlan,
  checkProviderTerms,
  containsSecret,
  normalizeLicense,
  simulateCanary,
  summarizeLicenses,
} from "../../scripts/compliance/lib.mjs";

test("license normalization preserves unknown and copyleft risk", () => {
  assert.deepEqual(normalizeLicense("Apache 2.0"), { normalized: "Apache-2.0", unknown: false, copyleft: false });
  assert.equal(normalizeLicense("NOASSERTION").unknown, true);
  assert.equal(normalizeLicense("AGPL-3.0-only").copyleft, true);
});

test("license summary counts unknown without inventing a conclusion", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "stage8-license-"));
  const document = path.join(dir, "packages.spdx.json");
  fs.writeFileSync(document, JSON.stringify({ packages: [
    { name: "known", licenseConcluded: "MIT" },
    { name: "unknown", licenseConcluded: "NOASSERTION", licenseDeclared: "NOASSERTION" },
  ] }));
  const manifest = path.join(dir, "manifest.json");
  fs.writeFileSync(manifest, JSON.stringify({ go: { file: document }, node: {}, containers: { files: [] } }));
  const result = summarizeLicenses(dir, manifest);
  assert.equal(result.normalization_status, "PASS");
  assert.equal(result.unknown_zero_status, "BLOCKED");
  assert.equal(result.unknown_count, 1);
});

test("provider checker fails closed on invalid JSON", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "stage8-provider-invalid-"));
  const file = path.join(dir, "providers.json");
  fs.writeFileSync(file, "{invalid");
  const result = checkProviderTerms(file, new Date("2026-09-01T00:00:00Z"));
  assert.equal(result.status, "FAIL");
  assert.equal(result.legal_authorization_status, "BLOCKED");
});

test("provider checker does not promote source-bound numbers into authorization", () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "stage8-provider-"));
  const file = path.join(dir, "providers.json");
  fs.writeFileSync(file, JSON.stringify({ providers: [{
    id: "fixture", name: "Fixture", lifecycle: "candidate", source_urls: ["https://example.invalid/terms"],
    reviewed_at: "2026-08-31", free_quota_type: "promo", commercial: "allowed_subject_to_terms",
    training: "not_used", region: "test", data_residency: "test", pooling: "prohibited",
    resale: "not_authorized", evidence_hash: "sha256:fixture", dimensions: [{ name: "quota", value: 1,
      production_fact: true, source_url: "https://example.invalid/terms", valid_until: "2026-09-02" }],
  }] }));
  const result = checkProviderTerms(file, new Date("2026-09-01T00:00:00Z"));
  assert.equal(result.parse_status, "PASS");
  assert.equal(result.numeric_claim_binding_status, "PASS");
  assert.equal(result.legal_authorization_status, "BLOCKED");
  assert.equal(result.numeric_values_are_registry_assertions_only, true);
});

test("privacy and canary plans distinguish readiness from production evidence", () => {
  const privacy = checkPrivacyPlan({ processes: {
    inventory: ["x"], export: ["x"], deletion: ["x"], retention: ["x"],
    legal_hold: ["x"], audit: ["x"], security_contact: ["x"],
  } });
  assert.equal(privacy.checklist_status, "PASS");
  assert.equal(privacy.test_tenant_rehearsal_status, "BLOCKED");

  const canary = simulateCanary({
    stages: [5, 25, 100].map((traffic_percent) => ({ traffic_percent, health_gate: { ok: true }, on_failure: "rollback" })),
    rollback: { data_loss_allowed: false, steps: ["a", "b", "c"] },
    schema_compatibility: { backward_compatible_required: true },
  });
  assert.equal(canary.dry_run_status, "PASS");
  assert.equal(canary.production_canary_status, "BLOCKED");
  assertStatusVocabulary(canary);
});

test("secret detector catches token-shaped evidence", () => {
  assert.equal(containsSecret("status PASS"), false);
  const tokenShapedEvidence = ["Bear", "er ", "abcdefghijklmnop", "qrstuvwxyz123456"].join("");
  assert.equal(containsSecret(tokenShapedEvidence), true);
});
