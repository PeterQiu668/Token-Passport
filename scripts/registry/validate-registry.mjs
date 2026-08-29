import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(here, "../..");
const target = path.resolve(process.argv[2] || path.join(root, "registry/providers.json"));
const schemaPath = path.join(root, "registry/provider-registry.schema.json");
const registry = JSON.parse(fs.readFileSync(target, "utf8"));
const schema = JSON.parse(fs.readFileSync(schemaPath, "utf8"));
const errors = [];
const required = schema.$defs.provider.required;
const enums = Object.fromEntries(Object.entries(schema.$defs.provider.properties)
  .filter(([, value]) => value.enum).map(([key, value]) => [key, value.enum]));

if (!Array.isArray(registry.providers) || registry.providers.length < 15) {
  errors.push("providers must contain at least 15 entries");
}

const ids = new Set();
for (const [index, provider] of (registry.providers || []).entries()) {
  const prefix = `providers[${index}]`;
  for (const key of required) if (!(key in provider)) errors.push(`${prefix}.${key} is required`);
  if (!/^[a-z0-9_]+$/.test(provider.id || "")) errors.push(`${prefix}.id is invalid`);
  if (ids.has(provider.id)) errors.push(`${prefix}.id is duplicated`);
  ids.add(provider.id);
  for (const [key, values] of Object.entries(enums)) {
    if (!values.includes(provider[key])) errors.push(`${prefix}.${key} has invalid value`);
  }
  if (!Array.isArray(provider.source_urls) || provider.source_urls.length === 0 || provider.source_urls.some(url => !/^https:\/\//.test(url))) {
    errors.push(`${prefix}.source_urls must contain official HTTPS evidence`);
  }
  if (!/^\d{4}-\d{2}-\d{2}$/.test(provider.reviewed_at || "")) errors.push(`${prefix}.reviewed_at must be YYYY-MM-DD`);
  if (!Array.isArray(provider.dimensions)) errors.push(`${prefix}.dimensions must be an array`);
  for (const [dimensionIndex, dimension] of (provider.dimensions || []).entries()) {
    const dp = `${prefix}.dimensions[${dimensionIndex}]`;
    for (const key of ["name", "value", "unit", "source_url", "production_fact", "reset_timezone", "valid_until", "discovery_mode"]) {
      if (!(key in dimension)) errors.push(`${dp}.${key} is required`);
    }
    if (dimension.production_fact && (dimension.value === null || !dimension.source_url || !dimension.valid_until)) {
      errors.push(`${dp}: production facts require value, source_url and valid_until`);
    }
    if (!dimension.production_fact && dimension.value !== null) {
      errors.push(`${dp}: unverified quota values must be null`);
    }
  }
  if (provider.pooling === "authorized" && provider.resale !== "authorized") errors.push(`${prefix}: pooling requires resale authorization`);
  if (provider.lifecycle === "ended" && (provider.reachability !== "ended" || provider.cost_mode !== "ended")) errors.push(`${prefix}: ended providers must be unreachable`);
  if (["none_confirmed", "ended"].includes(provider.free_quota_type) && provider.dimensions?.some(d => d.production_fact)) errors.push(`${prefix}: no free quota may be asserted`);
}

if (errors.length) {
  console.error(`Registry validation failed (${errors.length}):\n- ${errors.join("\n- ")}`);
  process.exit(1);
}
console.log(`Registry validation passed: ${registry.providers.length} providers, ${ids.size} unique ids.`);
