# ADR: Go-Live Web Stack

- Status: Accepted for phased migration
- Date: 2026-08-28
- Decision owners: Product and lead engineering Agent
- Scope: `apps/web`

## Context

The Release 0 console is a dependency-free TypeScript prototype that renders all views through `innerHTML` and rebinds every event after each render. It is useful as an executable contract, but it is a poor base for long-lived session state, partial updates, accessible forms, streamed Copilot output, or independent feature teams.

The product specification already names Next.js + TypeScript as the target stack. A stack decision is required before conversational Copilot work so that streaming behavior is not implemented twice.

## Decision

Adopt **Next.js + React + TypeScript using the App Router** for the Go-Live console.

- Route Handlers are the browser-facing BFF. Browsers never receive Control service tokens or internal service credentials.
- Server Components render authenticated shell and read-heavy pages; Client Components are limited to forms, live tables, protocol testing, and Copilot.
- The existing `/auth/session`, `/auth/login`, `/auth/logout`, and `/dev/*` behavior is the migration contract.
- HttpOnly + SameSite=Lax sessions, CSRF validation, same-origin checks, four-role navigation, and server-side RBAC/ABAC remain mandatory.
- Copilot streams through a BFF Route Handler using `ReadableStream`; the browser does not call provider APIs directly.
- Registry, model capability, receipt, and operation data come from Control/Gateway APIs. Production pages may not fall back to hard-coded success data.

## Session Decision

The in-memory Web session store is accepted only for the local and invite-only Alpha gate. Before a multi-instance deployment, sessions and login throttles move to Redis with bounded TTL, rotation on login, revocation on logout, and an auditable user/membership directory. Production also requires TLS, Secure cookies, managed secret storage, and MFA for `owner` and `platform_ops`.

## Migration

1. Freeze the current vanilla UI as the executable Release 0 reference; only security and contract fixes land there.
2. Create a Next.js shell with login/session recovery and the same role navigation tests.
3. Migrate overview, sources, gateway, routing, playground, receipts, then management views.
4. Port the Copilot panel last, after the API client and stream cancellation tests exist.
5. Switch the container entrypoint only after old and new browser contracts pass side by side.

No big-bang rewrite is allowed. The current console remains runnable until parity is demonstrated.

## Consequences

- Adds a framework build and dependency supply-chain surface.
- Removes whole-page rerender/event-rebind coupling and enables testable local state.
- Makes session and streaming boundaries explicit at the BFF.
- Requires a later dependency-install approval and lockfile review before implementation begins.

## Acceptance

- No client-controlled role or tenant identifiers.
- Member navigation has no management entries; `platform_ops` has no Relay/model path.
- Refresh restores an authenticated session without exposing the cookie token.
- Missing/wrong CSRF, expired session, forged role, and cross-tenant reads are rejected.
- Copilot streaming supports cancel, retry, bounded transcript storage, and redaction tests.
- The current Release 0 browser flows remain green until the final entrypoint switch.

## Interim Contract Update (2026-08-28)

A dependency installation for Next.js has not yet been approved. To close the
approved UI-parity gap without switching entrypoints, the vanilla reference now
contains an Alpha, non-streaming conversational Copilot and localized right-rail
updates. This is a contract/security fix, not a reversal of the target stack.

The Next.js migration, cancelable streaming, retry/cancel tests, Redis-backed
multi-instance sessions, and side-by-side browser parity remain required before
the Go-Live entrypoint can switch. The current Alpha must not be described as
meeting those production acceptance items.