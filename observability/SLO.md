# Release 0 SLO And Redaction Contract

## Service Indicators

- Gateway availability: successful health checks and non-provider 5xx rate.
- Gateway overhead: request processing time excluding upstream model latency.
- Reservation safety: oversell count, expired reservation count and settle lag.
- Streaming health: active streams, disconnect cancellation latency and route
  switches after lock (must remain zero).
- Security: credential-grant replay, cross-tenant denial, blocked provider URL
  and secret-redaction counters.

## Release Thresholds

- Mock non-streaming: 500 RPS for 10 minutes, error rate below 0.1%, gateway
  overhead P95 at or below 30 ms on the documented 4 vCPU / 8 GB profile.
- Streaming: 1,000 concurrent SSE sessions for 10 minutes without sustained
  goroutine, memory, file-descriptor or connection growth.
- Last-quota race: 200 concurrent requests with zero oversell.
- Secret exposure, cross-owner access, post-lock route switching and paid
  dispatch: zero.

Prompt bodies, response bodies, provider credentials, Relay Keys, cookies,
Authorization headers and tool arguments are never telemetry attributes.
