import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  assertStatusVocabulary,
  checkPrivacyPlan,
  checkProviderTerms,
  containsSecret,
  readJson,
  simulateCanary,
  summarizeLicenses,
  writeJson,
} from "./lib.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, "..", "..");
const output = path.join(root, "output", "go-live", "stage-8");
fs.mkdirSync(output, { recursive: true });

const checkedAt = new Date();
const license = summarizeLicenses(root, path.join(root, "output", "security", "sbom", "manifest.json"));
const providers = checkProviderTerms(path.join(root, "registry", "providers.json"), checkedAt);
const privacy = checkPrivacyPlan(readJson(path.join(root, "compliance", "privacy-process.json")));
const canary = simulateCanary(readJson(path.join(root, "compliance", "canary-plan.json")));

writeJson(path.join(output, "license-report.json"), license);
writeJson(path.join(output, "provider-terms-report.json"), providers);
writeJson(path.join(output, "privacy-report.json"), privacy);
writeJson(path.join(output, "canary-dry-run.json"), canary);

function stageReportStatus(stageDir) {
  if (!fs.existsSync(stageDir)) return "BLOCKED";
  const candidates = fs.readdirSync(stageDir)
    .filter((name) => name.endsWith(".json"))
    .sort((a, b) => fs.statSync(path.join(stageDir, b)).mtimeMs - fs.statSync(path.join(stageDir, a)).mtimeMs);
  const latestIndex = candidates.indexOf("latest.json");
  if (latestIndex > 0) candidates.unshift(...candidates.splice(latestIndex, 1));

  let status = "BLOCKED";
  for (const name of candidates) {
    try {
      const report = readJson(path.join(stageDir, name));
      const direct = report.status ?? report.stage_status;
      if (["PASS", "FAIL", "BLOCKED"].includes(direct)) return direct;
      if (typeof report.passed === "boolean") return report.passed ? "PASS" : "FAIL";
      const acceptance = Object.values(report.acceptance ?? {}).map((item) =>
        typeof item === "string" ? item : item?.status,
      );
      if (acceptance.length > 0) {
        return acceptance.includes("FAIL") ? "FAIL"
          : acceptance.every((item) => item === "PASS") ? "PASS" : "BLOCKED";
      }
    } catch {
      status = "FAIL";
    }
  }
  return status;
}

const previousStages = {};
for (let stage = 0; stage <= 7; stage += 1) {
  previousStages[`stage_${stage}`] = stageReportStatus(path.join(root, "output", "go-live", `stage-${stage}`));
}

const risks = [
  { id: "R8-001", severity: "HIGH", status: license.unknown_zero_status, owner: "Compliance", due_gate: "AC-093", risk: "SBOM license unknowns remain" },
  { id: "R8-002", severity: "HIGH", status: license.human_signoff_status, owner: "Legal", due_gate: "AC-093", risk: "Copyleft and distribution obligations lack signed conclusion" },
  { id: "R8-003", severity: "HIGH", status: providers.status, owner: "Provider Governance", due_gate: "AC-094", risk: "Provider registry or terms evidence is incomplete" },
  { id: "R8-004", severity: "HIGH", status: providers.legal_authorization_status, owner: "Legal", due_gate: "AC-094", risk: "Real Provider pooling/resale authorization is not verified" },
  { id: "R8-005", severity: "HIGH", status: privacy.test_tenant_rehearsal_status, owner: "Privacy", due_gate: "AC-095", risk: "Export, deletion and retention have not run on a test tenant" },
  { id: "R8-006", severity: "HIGH", status: canary.production_canary_status, owner: "Release Manager", due_gate: "AC-096", risk: "Production canary and rollback are not executed" },
  { id: "R8-007", severity: "HIGH", status: "BLOCKED", owner: "Lead", due_gate: "AC-097", risk: "Prior stages are not all closed" },
];
const riskRegister = {
  schema_version: "stage8-risk-register-v1",
  status: risks.some((risk) => risk.status === "FAIL") ? "FAIL" : "BLOCKED",
  checked_at: checkedAt.toISOString(),
  critical_open: 0,
  high_open: risks.filter((risk) => risk.severity === "HIGH" && risk.status !== "PASS").length,
  risks,
};
writeJson(path.join(output, "final-risk-register.json"), riskRegister);

const acceptance = {
  "AC-093": license.status,
  "AC-094": providers.status,
  "AC-095": privacy.status,
  "AC-096": canary.status,
  "AC-097": "BLOCKED",
};
const repositoryScanPath = path.join(output, "repository-secret-scan.json");
const repositorySecretScanStatus = fs.existsSync(repositoryScanPath) ? readJson(repositoryScanPath).status : "BLOCKED";
const latest = {
  schema_version: "token-passport-go-live-status-v1",
  stage: 8,
  checked_at: checkedAt.toISOString(),
  status: Object.values(acceptance).includes("FAIL") ? "FAIL" : "BLOCKED",
  non_blocked_implementation_status: [license.inventory_status, privacy.checklist_status, canary.dry_run_status].includes("FAIL") ? "FAIL" : "PASS",
  acceptance,
  previous_stages: previousStages,
  legal_signoff_status: "BLOCKED",
  real_provider_authorization_status: "BLOCKED",
  production_canary_status: "BLOCKED",
  repository_secret_scan_status: repositorySecretScanStatus,
  no_public_saas_claim: true,
};
assertStatusVocabulary(latest);
writeJson(path.join(output, "latest.json"), latest);

const evidenceFiles = fs.readdirSync(output).filter((name) => name.endsWith(".json"));
const secretHit = evidenceFiles.some((name) => containsSecret(fs.readFileSync(path.join(output, name), "utf8")));
const evidence = {
  status: secretHit ? "FAIL" : "PASS",
  status_vocabulary_status: "PASS",
  secret_scan_status: secretHit ? "FAIL" : "PASS",
  files_scanned: evidenceFiles.length,
};
assertStatusVocabulary(evidence);
writeJson(path.join(output, "evidence-safety.json"), evidence);

if (secretHit) process.exitCode = 1;
console.log(JSON.stringify({ stage_8: latest.status, evidence: evidence.status }));
