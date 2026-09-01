# Metrics And Alerts Inventory

Metric names below are the Stage 6 instrumentation contract. Presence in this
file does not prove that every service currently emits the metric.

| Metric | Type | Required labels | Alert/use |
|---|---|---|---|
| `passport_http_requests_total` | counter | service, route_class, protocol, status_class | availability/error rate |
| `passport_gateway_overhead_seconds` | histogram | protocol, streaming, route_class | Passport-owned latency |
| `passport_provider_attempts_total` | counter | provider, model_family, outcome, error_class | Provider health |
| `passport_provider_latency_seconds` | histogram | provider, model_family, outcome | Provider latency |
| `passport_sse_active` | gauge | route_class | streaming saturation |
| `passport_sse_completions_total` | counter | route_class, outcome | completion SLI |
| `passport_rate_limit_rejections_total` | counter | limit_layer, route_class | abuse/capacity |
| `passport_circuit_state` | gauge | provider, model_family, state | circuit health |
| `passport_queue_depth` | gauge | queue | backpressure |
| `passport_db_pool_connections` | gauge | state | PostgreSQL pool |
| `passport_redis_operations_total` | counter | operation, outcome | Redis health |
| `passport_quota_mismatch_total` | counter | quota_type | ledger safety |
| `passport_credential_decrypt_failures_total` | counter | provider, error_class | KMS/security |
| `passport_security_events_total` | counter | event_class, disposition | isolation/abuse |
| `passport_telemetry_redaction_failures_total` | counter | signal_type | telemetry quarantine |

Every alert in `prometheus-alerts.yaml` must include severity, owner, SLO class,
summary, impact and a repository-local runbook path. Production notification
receivers and routing are intentionally absent from the repository and remain a
deployment gate.
