# Evidence Preservation Runbook

## Principles

- Preserve the minimum necessary evidence with read-only collection where
  possible.
- Never add prompt/response bodies, credentials, cookies, MFA material or raw
  account identifiers to an incident record.
- Record UTC time, collector role, source, query window, command, exit code,
  byte size and SHA-256 for every artifact.
- Store evidence in the approved restricted incident repository. The Stage 6
  output folder contains only sanitized exercise evidence.

## Collection Order

1. Record deployment image/config digests and orchestrator event IDs.
2. Export sanitized edge rule events and alert state transitions.
3. Export aggregate metrics and trace IDs for the bounded time window.
4. Export audit event IDs and receipt IDs without secret-bearing payloads.
5. Record relevant database/Redis health metadata without values or statements.
6. Hash every artifact and create a custody log. Do not modify originals.

## Telemetry Exposure

If prohibited content is detected, stop or quarantine the affected exporter,
preserve access/audit metadata, identify retention and replica scope, and start
credential rotation where a secret may have been exposed. Deletion must follow
security/legal approval and be recorded; do not destroy evidence ad hoc.

## Custody Record

```text
artifact_id | source | utc_window | collected_by_role | sha256 | storage_ref |
access_restriction | transfer_history
```
