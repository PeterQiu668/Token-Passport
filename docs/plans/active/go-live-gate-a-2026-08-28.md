# Go-Live Gate A Execution Plan

- Owner: lead Codex agent
- Started: 2026-08-28
- Source: `docs/prompts/CODEX_GO_LIVE_PROMPT.md`
- Goal: make the private BYOK product usable by 5-10 invited testers without weakening tenant, credential, cost, or resale boundaries.

## Invariants

- Personal `member_owned` credentials never serve another user.
- `organization_api` is the only team-shareable credential scope.
- Client input never selects or elevates role.
- All browser mutations require an authenticated HttpOnly session and CSRF proof.
- `platform_ops` cannot issue tenant Relay Keys or invoke tenant models.
- Unknown or exhausted free quota fails closed; paid fallback remains disabled.

## Gate A Acceptance

- A1: email/password login backed by server-side session; cookie is HttpOnly, SameSite=Lax, scoped to `/` and Secure in production.
- A1: CSRF token is required for every state-changing `/dev/*` request after login.
- A1: forged `role`, expired session, cross-tenant access, missing/wrong CSRF all fail.
- A2: effective role comes only from the authenticated server session.
- A2: production has four roles: owner, admin, member, platform_ops.
- A2: member navigation contains no management entries; platform_ops has no model/Relay execution path.
- A3: `/v1/models` exposes the complete alias family with status and modalities.
- A6: Web stack ADR is accepted before conversational Copilot work.

## Work Split

1. Lead: A1/A2 BFF authentication, session, CSRF, frontend login and role-aware navigation.
2. Capability Agent: A3 model aliases and model-level capability contract.
3. Architecture Agent: A6 Web stack ADR and migration decision.

## Verification

- Unit/static tests for password verification, cookie flags, CSRF, expiry and role forgery.
- Isolated bridge integration test with two tenants and four roles.
- Existing Go, contracts, security, SDK, secret scan and Quick release gates remain green.
- Browser test covers unauthenticated login view, authenticated owner flow, member navigation and logout.

## Known External Blocks

- B1 requires two user-owned, terms-compliant provider credentials injected locally.
- B3 production KMS/Vault/MFA/mTLS requires deployment infrastructure decisions.
- C requires the contract 4 vCPU/8GB environment and real-provider latency profile.

## Progress 2026-08-28

- A1 complete in source: PBKDF2 invite credentials, server-side opaque sessions, HttpOnly/SameSite cookies, CSRF and same-origin checks, login throttling, logout revocation and expiry tests.
- A2 complete in source: four effective roles, no client role parameter, server-derived actor, role navigation filters, same-role user isolation and platform_ops Relay/model denial.
- A3 API catalog complete: ten aliases include status, modalities and model_capabilities; source-page registry rendering remains a separate A3 UI task.
- A6 complete: `docs/decisions/WEB_STACK_GO_LIVE.md` accepts phased Next.js migration and freezes the vanilla console as the parity reference.
- Verification green: `go test ./...`, Web 4/4 auth tests, static/build/layout tests, secure bridge smoke, 14 security QA cases (12 pass, 2 live-only skipped), contract validation and secret scan.
- Runtime switch not complete: normal Compose rebuild failed twice on Docker Hub metadata EOF. Offline `:go-live` image build was proposed but not executed because the approval channel rejected it. `http://127.0.0.1:13000/` still serves the prior container image.
- Existing database role rows are not destructively rewritten. Fresh schema accepts four roles; any populated legacy memberships require an explicitly approved migration and backup plan.