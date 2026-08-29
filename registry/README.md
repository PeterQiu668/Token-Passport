# Capacity Registry

Release 0 machine-readable provider facts derived from
`docs/CAPACITY_ECOSYSTEM_2026-08.md`.

## Files

- `providers.json`: 15 provider records, including the GitHub Models tombstone.
- `provider-registry.schema.json`: JSON Schema Draft 2020-12 contract.
- `../scripts/registry/validate-registry.mjs`: dependency-free structural and
  safety validation.
- `../scripts/registry/test-registry.mjs`: validation smoke test.

## Validation

```powershell
node .\scripts\registry\validate-registry.mjs
node .\scripts\registry\test-registry.mjs
```

Unknown or model/account-dependent quota values use `value: null`,
`production_fact: false`, and an explicit `discovery_mode`. Confirmed numbers
must include an official source and a bounded `valid_until`. Registry entries
never authorize credential pooling or resale by implication.

## Backlog evidence

- `R0-101`: 15 providers have official sources, review date, lifecycle,
  training, commercial, identity, payment, reachability, residency and
  confidence fields.
- `R0-105`: quota types and dimensions are separate; dimensions carry source,
  production-fact status, reset timezone, validity and discovery method.
