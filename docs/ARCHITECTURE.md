# Architecture

## System Map

```mermaid
flowchart LR
  Clients["OpenAI / Anthropic SDKs and Apps"] --> Edge["Edge Gateway"]
  Browser["Next.js Console and Admin"] --> Control["Go Control API"]
  Edge --> IR["Canonical Request IR"]
  IR --> Policy["Policy + Tier Gate"]
  Policy --> Redis["Atomic Reserve / Rate / Breaker"]
  Policy --> Transport["LiteLLM or Native Transport Adapter"]
  Transport --> Providers["User-owned Provider APIs"]
  Control --> Vault["KMS / Vault Envelope Encryption"]
  Control --> Postgres["Registry / Ledger / Receipt / Audit"]
  Providers --> Postgres
```

## Ownership And Boundaries

- **Passport-owned code**: provider registry, user connection state, credential
  reference, quota confidence, routing decision, receipt, security policy, and
  white-label experience.
- **Protocol/data plane**: Go owns OpenAI Responses/Chat and Anthropic Messages
  ingress, Canonical IR, auth, policy, atomic reservation, streaming and receipt
  correlation.
- **Transport foundation**: LiteLLM OSS or a native adapter translates and calls
  one exact provider/model. It has no routing, fallback or budget authority.
- **New API**: design reference or future licensed adapter only; it is not the
  Release 0 core or system of record.
- **Provider-owned surfaces**: signup, identity verification, billing account,
  API key creation, actual model availability, and upstream terms.

The Passport Policy Engine makes the decision before dispatch. The relay must
not select a different paid route after policy has approved a free-only route.

## Production Request Contract

1. Authenticate the Passport Relay Key and identify tenant/user.
2. Convert the ingress protocol into Canonical Request IR; strict mode rejects
   semantics that cannot be represented without loss.
3. Classify request requirements without a paid model call.
4. Select candidates filtered by owner, verification, terms, quota, model
   capability, health and budget policy.
5. Atomically reserve quota/concurrency and issue a one-time credential grant.
6. Dispatch only the selected eligible connection through the transport adapter.
7. Reconcile actual usage/cost/error to the ledger and create a receipt.
8. Return the model output in the ingress protocol plus a non-secret route ID;
   expose detailed
   receipt through an authenticated console endpoint.

## Source, Generated Output, And External Inputs

- `src/` contains hand-authored interactive prototypes. `prototype-v4.html` is
  the final development-reference prototype; older versions remain historical.
- `previews/` contains browser screenshots, never source of truth.
- `output/` contains generated validation artifacts.
- No secret, real provider key, prompt body, or customer data belongs in this
  repository.

## Key Commands

Prototype serving and visual verification commands will be recorded with the
prototype implementation. Release 0 services will use Docker Compose with
PostgreSQL and Redis; no production deployment command is approved yet.

## Constraints

- User credentials are isolated by tenant and user.
- `free-only` is a hard policy gate for initial dispatch and retry/fallback.
- Do not automate account farming, login, CAPTCHA, payment, or identity flows.
- LiteLLM dependencies, New API AGPL implications and all upstream provider
  terms require review before commercial distribution or public service.
- Consumers' ChatGPT/Codex/OAuth subscription credentials are not team API
  capacity; Release 0 rejects their import and sharing.

Detailed protocol, concurrency, security and release decisions are binding in
`PLATFORM_ARCHITECTURE_FINAL.md` after product-owner approval.
