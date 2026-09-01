# P1 Incident Response Runbook

## Trigger

Declare P1 for confirmed or credible cross-tenant exposure, credential misuse,
quota oversell, telemetry secret/body exposure, loss of admission control,
post-lock route switching, or broad Passport unavailability.

## Roles

| Role | Responsibility |
|---|---|
| Incident commander | severity, decisions, timeline and exit criteria |
| Operations lead | containment, rollback and dependency coordination |
| Security lead | access control, credential scope and evidence custody |
| Communications lead | internal cadence, status updates and customer notice |
| Scribe | immutable timeline, commands, approvals and evidence hashes |

One person may hold multiple roles in a small team, but incident commander and
scribe must both be named in the record.

## First 15 Minutes

1. Open an incident ID and record detection time, source, affected release and
   initial scope. Do not paste request bodies or secrets.
2. Assign roles and establish a 15-minute update cadence.
3. Freeze non-incident deploys and configuration changes.
4. Choose the narrowest reversible containment: disable an affected route,
   lower admission, fail closed, quarantine telemetry export, or direct traffic
   to the last approved release.
5. Preserve evidence using `EVIDENCE_PRESERVATION.md` before volatile data ages
   out. Never collect prohibited customer content merely for investigation.
6. Decide whether credential rotation or tenant notification is required.

## Diagnosis Order

1. Confirm the alert from an independent signal.
2. Separate Passport-owned errors from external Provider errors.
3. Correlate sanitized `request_id -> attempt_id -> receipt_id`; do not query by
   body content or credential.
4. Compare current and previous release/config digests.
5. Check Redis, PostgreSQL, queue, connection pool, circuit and edge rule health.
6. Record hypotheses and falsifying evidence in the incident timeline.

## Recovery And Exit

- Recovery must have an owner, approval, exact target digest and abort criteria.
- Use the rollback drill output as a checklist; production execution must be
  performed by the approved deployment system.
- Observe at least two normal alert evaluation windows after recovery.
- Confirm no cross-tenant access, oversell, secret/body telemetry, or unintended
  paid routing occurred.
- Move to monitoring only after the incident commander records the decision.
- Schedule a blameless review with corrective owners and dates.
