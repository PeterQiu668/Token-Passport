import { readFileSync } from "node:fs";
import { resolve } from "node:path";

const root = resolve(import.meta.dirname, "../..");
const read = (path) => readFileSync(resolve(root, path), "utf8");
const policy = JSON.parse(read("infra/data/reliability-policy.json"));
const topology = JSON.parse(read("infra/data/ha-topology.json"));
const backup = read("scripts/data/Invoke-PostgresBackupRestore.ps1");
const migrations = read("scripts/data/Invoke-PostgresMigrationsLocked.ps1");
const redis = read("scripts/data/Test-RedisReliability.ps1");

const checks = [];
const check = (name, condition) => {
  if (!condition) throw new Error(`FAIL ${name}`);
  checks.push(name);
};

check("RPO target is at most 15 minutes", policy.postgres.rpo_target_seconds <= 900);
check("RTO target is at most 60 minutes", policy.postgres.rto_target_seconds <= 3600);
check("backup uses SHA256", policy.postgres.backup_hash === "SHA256");
check("restore target is generated and isolated", policy.postgres.restore_target === "generated_isolated_database");
check("backup script refuses production-looking targets", /refuses production-looking database names/.test(backup));
check("backup script verifies rows and fingerprints", /row_count_match/.test(backup) && /fingerprint_match/.test(backup));
check("backup script never deletes Docker volumes", !/docker\s+volume\s+(rm|prune)/i.test(backup));
check("migration runner uses a session advisory lock", /pg_advisory_lock/.test(migrations) && /pg_advisory_unlock/.test(migrations));
check("migration runner fails on SQL errors", /ON_ERROR_STOP/.test(migrations));
check("Redis check verifies AOF and fail closed", /appendonly/.test(redis) && /FailsClosed/.test(redis));
check("all four data-plane services require three replicas", topology.data_plane.length === 4 && topology.data_plane.every((item) => item.minimum_replicas >= 3));
check("PostgreSQL HA requires three instances", topology.postgres.minimum_instances >= 3 && topology.postgres.automatic_failover_required === true);
check("Redis HA requires three data nodes", topology.redis.minimum_data_nodes >= 3 && topology.redis.automatic_failover_required === true);
check("production operations remain forbidden", policy.evidence.allow_production_operations === false);
check("volume deletion remains forbidden", policy.evidence.allow_volume_deletion === false);

console.log(JSON.stringify({ status: "PASS", checks: checks.length }, null, 2));
