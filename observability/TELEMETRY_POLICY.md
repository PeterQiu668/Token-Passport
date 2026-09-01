# Telemetry Collection Policy

## Allowed Correlation

- `request_id`, `attempt_id`, `receipt_id`, `trace_id` and `span_id` may be
  collected when they are random identifiers and never embed customer data.
- Tenant and user identifiers must be one-way hashed with an environment-bound
  salt before export. They are for hot-tenant and isolation analysis only.
- Route class, protocol, provider name, model family, error class, HTTP status,
  duration and bounded counters are allowed.

## Never Collect

The following are prohibited in traces, metrics, logs, exemplars, baggage,
resource attributes, alert annotations and dashboard variables:

- Prompt, response, message, embedding, image/audio content and tool arguments.
- `Authorization`, `Cookie`, `Set-Cookie`, Relay Key, Provider API key, session
  token, credential grant, MFA seed, OTP and recovery code.
- Raw request/response body, query string, database statement and Provider error
  body.
- Raw tenant/user/account email or external identity.

Collection must be denied at instrumentation first. Collector redaction is a
defense-in-depth control, not permission to emit prohibited data. A detected
exposure is P1: quarantine the telemetry sink, preserve access logs, rotate any
affected secret and follow the incident runbook.

## Cardinality Limits

- Never label metrics with request, attempt, receipt, Relay Key or raw tenant ID.
- Provider, model family, protocol, status class, error class and region are
  bounded dimensions.
- Hashed tenant labels are permitted only on a sampled hot-tenant diagnostic
  metric with a configured top-K limit and short retention.
