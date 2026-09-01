# Provider Adapter Contracts

Release 0 has two outbound protocol families:

- openai_compatible: OpenAI Chat Completions wire format, including DeepSeek.
- anthropic_messages: Anthropic-native Messages wire format.

A production route declares adapter explicitly. The legacy deterministic
mock-free route may omit it for backward compatibility. The adapter receives
one exact route and one owner-bound, one-time credential grant. It has no
authority to select another provider, connection, tenant, user, or credential.

The transport sends only user BYOK credentials through the provider's official
authentication header. Raw credentials, provider error messages, and raw
provider request IDs are absent from canonical events and metadata. Request IDs
are represented only by a short SHA-256 fingerprint.

HTTP 401/403 and 429 are returned without an adapter retry. A 429 preserves
Retry-After. HTTP 5xx and network timeouts may retry the same exact route,
before any stream event is exposed, up to Canonical policy.max_attempts
(1-3). Once a visible text or tool event is emitted, route_locked=true and a
stream interruption is terminal for that dispatch.