import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

export const STATUSES = new Set(["PASS", "FAIL", "BLOCKED"]);

export function readJson(file) {
  return JSON.parse(fs.readFileSync(file, "utf8").replace(/^\uFEFF/, ""));
}

export function writeJson(file, value) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, `${JSON.stringify(value, null, 2)}\n`, "utf8");
}

export function sha256File(file) {
  return crypto.createHash("sha256").update(fs.readFileSync(file)).digest("hex");
}

const LICENSE_ALIASES = new Map([
  ["APACHE 2.0", "Apache-2.0"],
  ["APACHE-2", "Apache-2.0"],
  ["BSD 2-CLAUSE", "BSD-2-Clause"],
  ["BSD 3-CLAUSE", "BSD-3-Clause"],
  ["MIT LICENSE", "MIT"],
  ["ISC LICENSE", "ISC"],
]);

export function normalizeLicense(expression) {
  const raw = String(expression ?? "").trim();
  if (!raw || /^(NOASSERTION|NONE|UNKNOWN|UNLICENSED)$/i.test(raw)) {
    return { normalized: "UNKNOWN", unknown: true, copyleft: false };
  }
  const direct = LICENSE_ALIASES.get(raw.toUpperCase());
  const normalized = direct ?? raw.replace(/\s+/g, " ");
  return {
    normalized,
    unknown: false,
    copyleft: /(?:^|[^A-Z])(A?GPL|LGPL|MPL|EPL|CDDL)-/i.test(normalized),
  };
}

function manifestFile(root, manifestDir, declared) {
  if (!declared) return null;
  if (fs.existsSync(declared)) return declared;
  const local = path.join(manifestDir, path.basename(declared));
  if (fs.existsSync(local)) return local;
  const fallback = path.join(root, "output", "security", "sbom", path.basename(declared));
  return fs.existsSync(fallback) ? fallback : declared;
}

export function summarizeLicenses(root, manifestPath) {
  let manifest;
  try {
    manifest = readJson(manifestPath);
  } catch (error) {
    return {
      status: "FAIL",
      inventory_status: "FAIL",
      normalization_status: "BLOCKED",
      unknown_zero_status: "BLOCKED",
      human_signoff_status: "BLOCKED",
      reason: `SBOM_MANIFEST_INVALID:${error.name}`,
    };
  }

  const manifestDir = path.dirname(manifestPath);
  const declared = [manifest.go?.file, manifest.node?.file, ...(manifest.containers?.files ?? [])];
  const files = declared.map((item) => manifestFile(root, manifestDir, item)).filter(Boolean);
  const counts = new Map();
  const unknown = [];
  const copyleft = [];
  let packages = 0;

  try {
    for (const file of files) {
      const document = readJson(file);
      for (const pkg of document.packages ?? []) {
        packages += 1;
        const concluded = pkg.licenseConcluded;
        const declaredLicense = pkg.licenseDeclared;
        const selected = concluded && concluded !== "NOASSERTION" ? concluded : declaredLicense;
        const license = normalizeLicense(selected);
        counts.set(license.normalized, (counts.get(license.normalized) ?? 0) + 1);
        const item = { document: path.basename(file), package: pkg.name ?? "UNNAMED" };
        if (license.unknown) unknown.push(item);
        if (license.copyleft) copyleft.push({ ...item, license: license.normalized });
      }
    }
  } catch (error) {
    return {
      status: "FAIL",
      inventory_status: "FAIL",
      normalization_status: "BLOCKED",
      unknown_zero_status: "BLOCKED",
      human_signoff_status: "BLOCKED",
      reason: `SBOM_DOCUMENT_INVALID:${error.name}`,
    };
  }

  const inventoryStatus = files.length > 0 && packages > 0 ? "PASS" : "FAIL";
  const unknownStatus = unknown.length === 0 ? "PASS" : "BLOCKED";
  return {
    status: inventoryStatus === "FAIL" ? "FAIL" : "BLOCKED",
    inventory_status: inventoryStatus,
    normalization_status: "PASS",
    unknown_zero_status: unknownStatus,
    human_signoff_status: "BLOCKED",
    source_manifest_sha256: sha256File(manifestPath),
    documents: files.length,
    packages,
    normalized_license_counts: Object.fromEntries([...counts.entries()].sort()),
    unknown_count: unknown.length,
    unknown,
    copyleft_review_count: copyleft.length,
    copyleft_review: copyleft,
    reason: unknown.length > 0
      ? "UNKNOWN_LICENSES_AND_HUMAN_DISTRIBUTION_REVIEW_OPEN"
      : "HUMAN_DISTRIBUTION_REVIEW_OPEN",
  };
}

const REQUIRED_PROVIDER_FIELDS = [
  "id", "name", "lifecycle", "source_urls", "reviewed_at", "free_quota_type",
  "commercial", "training", "region", "data_residency", "pooling", "resale",
  "evidence_hash",
];

function unknownLegalValue(value) {
  return value == null || value === "" || value === "unknown";
}

export function checkProviderTerms(registryPath, checkedAt = new Date()) {
  let registry;
  try {
    registry = readJson(registryPath);
  } catch (error) {
    return {
      status: "FAIL",
      parse_status: "FAIL",
      field_completeness_status: "BLOCKED",
      numeric_claim_binding_status: "BLOCKED",
      legal_authorization_status: "BLOCKED",
      reason: `REGISTRY_INVALID_JSON:${error.name}`,
    };
  }

  if (!Array.isArray(registry.providers)) {
    return {
      status: "FAIL",
      parse_status: "PASS",
      field_completeness_status: "FAIL",
      numeric_claim_binding_status: "BLOCKED",
      legal_authorization_status: "BLOCKED",
      reason: "REGISTRY_PROVIDERS_NOT_ARRAY",
    };
  }

  const findings = [];
  const numericFindings = [];
  const inScope = registry.providers.filter((provider) => provider.lifecycle !== "ended");
  for (const provider of inScope) {
    const missing = REQUIRED_PROVIDER_FIELDS.filter((field) => {
      const value = provider[field];
      if (field === "source_urls") return !Array.isArray(value) || value.length === 0;
      return unknownLegalValue(value);
    });
    if (missing.length > 0) findings.push({ provider_id: provider.id ?? "UNNAMED", missing });

    for (const dimension of provider.dimensions ?? []) {
      if (typeof dimension.value !== "number") continue;
      const validUntil = dimension.valid_until ? Date.parse(dimension.valid_until) : Number.NaN;
      const sourceBound = Boolean(
        dimension.production_fact === true &&
        dimension.source_url &&
        provider.reviewed_at &&
        Number.isFinite(validUntil) &&
        validUntil >= checkedAt.getTime(),
      );
      if (!sourceBound) {
        numericFindings.push({
          provider_id: provider.id,
          dimension: dimension.name,
          reason: "NUMERIC_VALUE_NOT_SOURCE_BOUND_OR_EXPIRED",
        });
      }
    }
  }

  const live = registry.providers.filter((provider) => provider.lifecycle === "live");
  const unauthorizedLive = live.filter((provider) =>
    provider.pooling !== "authorized" || provider.resale !== "authorized" || !provider.authorization_evidence_hash,
  );
  const completeness = findings.length === 0 ? "PASS" : "BLOCKED";
  const numeric = numericFindings.length === 0 ? "PASS" : "FAIL";
  const authorization = live.length > 0 && unauthorizedLive.length === 0 ? "PASS" : "BLOCKED";
  return {
    status: numeric === "FAIL" ? "FAIL" : completeness === "PASS" && authorization === "PASS" ? "PASS" : "BLOCKED",
    parse_status: "PASS",
    field_completeness_status: completeness,
    numeric_claim_binding_status: numeric,
    legal_authorization_status: authorization,
    registry_sha256: sha256File(registryPath),
    providers_total: registry.providers.length,
    providers_in_review_scope: inScope.length,
    explicit_live_providers: live.length,
    incomplete_provider_count: findings.length,
    findings,
    numeric_claim_findings: numericFindings,
    unauthorized_live_provider_count: unauthorizedLive.length,
    numeric_values_are_registry_assertions_only: true,
    reason: authorization === "BLOCKED"
      ? "REAL_PROVIDER_AUTHORIZATION_AND_EXPLICIT_LIVE_SCOPE_NOT_VERIFIED"
      : "PROVIDER_TERMS_GATE_COMPLETE",
  };
}

export function checkPrivacyPlan(plan) {
  const required = ["inventory", "export", "deletion", "retention", "legal_hold", "audit", "security_contact"];
  const missing = required.filter((key) => !plan.processes?.[key] || plan.processes[key].length === 0);
  return {
    status: missing.length === 0 ? "BLOCKED" : "FAIL",
    checklist_status: missing.length === 0 ? "PASS" : "FAIL",
    test_tenant_rehearsal_status: "BLOCKED",
    missing_processes: missing,
    reason: missing.length === 0 ? "REAL_TEST_TENANT_REHEARSAL_NOT_EXECUTED" : "PRIVACY_PROCESS_INCOMPLETE",
  };
}

export function simulateCanary(plan) {
  const expected = [5, 25, 100];
  const actual = (plan.stages ?? []).map((stage) => stage.traffic_percent);
  const stagesValid = JSON.stringify(actual) === JSON.stringify(expected) &&
    plan.stages.every((stage) => stage.health_gate && stage.on_failure === "rollback");
  const rollbackValid = Array.isArray(plan.rollback?.steps) && plan.rollback.steps.length >= 3 &&
    plan.rollback?.data_loss_allowed === false;
  const compatibilityValid = plan.schema_compatibility?.backward_compatible_required === true;
  const dryRun = stagesValid && rollbackValid && compatibilityValid ? "PASS" : "FAIL";
  return {
    status: dryRun === "PASS" ? "BLOCKED" : "FAIL",
    dry_run_status: dryRun,
    production_canary_status: "BLOCKED",
    production_rollback_status: "BLOCKED",
    stages_status: stagesValid ? "PASS" : "FAIL",
    rollback_plan_status: rollbackValid ? "PASS" : "FAIL",
    schema_compatibility_plan_status: compatibilityValid ? "PASS" : "FAIL",
    production_actions_executed: false,
    reason: dryRun === "PASS" ? "PRODUCTION_CANARY_AND_ROLLBACK_NOT_EXECUTED" : "CANARY_PLAN_INVALID",
  };
}

export function containsSecret(text) {
  const patterns = [
    /-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----/,
    /\bsk-[A-Za-z0-9_-]{16,}\b/,
    /\b(?:ghp|github_pat)_[A-Za-z0-9_]{16,}\b/,
    /\bBearer\s+[A-Za-z0-9._~-]{20,}\b/i,
  ];
  return patterns.some((pattern) => pattern.test(text));
}

export function assertStatusVocabulary(value, pathName = "report") {
  if (value && typeof value === "object") {
    for (const [key, child] of Object.entries(value)) {
      if ((key === "status" || key.endsWith("_status")) && !STATUSES.has(child)) {
        throw new Error(`${pathName}.${key} has invalid status: ${child}`);
      }
      assertStatusVocabulary(child, `${pathName}.${key}`);
    }
  }
}
