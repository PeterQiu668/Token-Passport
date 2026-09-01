# Incident Communications Runbook

## Cadence

- P1 internal updates every 15 minutes until contained, then every 30 minutes.
- Customer-facing updates use the approved status channel after impact is
  confirmed. No repository script sends notifications.
- Legal/security review is required before describing suspected data exposure.

## Internal Update Template

```text
Incident: INCIDENT-ID
Severity: P1
State: investigating | contained | monitoring | resolved
Started: UTC-TIMESTAMP
Impact: bounded description without customer content
Affected surface: service/route class/region
Actions completed: sanitized summary
Next action and owner: role, not personal contact data
Next update: UTC-TIMESTAMP
```

## External Update Template

```text
We are investigating degraded service affecting a bounded product surface.
Traffic protections remain active. We will provide the next update at
UTC-TIMESTAMP. Do not include internal identifiers, Provider credentials,
customer content, speculative root cause, or unsupported recovery estimates.
```

## Resolution Template

State the observed impact window, restored functions, remaining customer
actions, and review commitment. Do not claim no data exposure until the security
lead has documented the evidence supporting that conclusion.
