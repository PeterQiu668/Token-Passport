# Release 0 Security QA Findings

> Resolution 2026-08-27: SEC-001 through SEC-004 were fixed by the lead agent.
> The source contract gate now passes 12/12; the two live smoke cases remain
> pending until Control and Transport are running. The original findings below
> are retained as regression evidence.

Date: 2026-08-27

Scope: `control-api`, `policy`, `transport-adapter`

Acceptance coverage: AC-002~004, AC-037~042, AC-048

Release gate: **BLOCKED**

The source-contract suite confirms that AES-GCM AAD, Relay Key hashing,
owner-scoped public reads, one-time grants, SSRF controls, ordinary subscription
filtering, and the Release 0 wallet lock exist. Four cross-service authorization
gaps remain open. No production code was changed during this review.

## SEC-001 - P0 - Grant issuance trusts body ownership

Status: Open

Acceptance criteria: AC-003, AC-039

`POST /internal/v1/credential-grants` checks only the shared internal service
token. It does not require `X-Token-Passport-Tenant-ID` and
`X-Token-Passport-User-ID`, nor compare those headers with `GrantBinding`.
Every service holding the shared token can therefore mint a grant for another
owner when it knows a valid connection binding.

Minimum reproduction against a running control API:

```http
POST /internal/v1/credential-grants
X-Internal-Service-Token: <development-token>
Content-Type: application/json

{
  "tenant_id": "<owner-tenant>",
  "user_id": "<owner-user>",
  "request_id": "req_sec_001",
  "connection_id": "<active-owner-connection>",
  "provider_id": "mock-free",
  "model": "mock-free-chat",
  "target_host": "mock-provider:8090",
  "ttl_seconds": 30
}
```

Observed from source: the request can reach `201` without owner headers.
Required fix verification: missing headers must return 401/403; mismatched
headers must return 403; neither case may create a grant. Prefer distinct
service identities over a single token shared by all internal services.

## SEC-002 - P0 - Receipt ingestion permits cross-owner writes

Status: Open

Acceptance criteria: AC-004

`POST /internal/v1/receipts` accepts `tenant_id` and `user_id` entirely from the
body. The handler does not authenticate an owner projection or compare it with
the receipt. A service with the common internal token can create or poison a
receipt in another user's namespace. Public reads remain scoped, so this is an
integrity violation rather than a confirmed disclosure.

Minimum reproduction:

```http
POST /internal/v1/receipts
X-Internal-Service-Token: <development-token>
X-Token-Passport-Tenant-ID: <user-a-tenant>
X-Token-Passport-User-ID: <user-a-id>
Content-Type: application/json

{
  "request_id": "req_sec_002",
  "tenant_id": "<user-a-tenant>",
  "user_id": "<user-b-id>",
  "status": "succeeded",
  "model_alias": "free-quick",
  "usage": {},
  "attempts": [],
  "cost_microunits": 0,
  "created_at": "2026-08-27T00:00:00Z"
}
```

Observed from source: the owner headers are ignored and the write can return
`201`. Required fix verification: a body/header owner mismatch returns 403 and
does not insert or alter a receipt.

## SEC-003 - P0 - Stream lock bypasses security eligibility filters

Status: Open

Acceptance criteria: AC-003, AC-042

`policy.Evaluate` returns the candidate matching `LockedRouteID` before calling
`reject`. A locked candidate is therefore not rechecked for tenant, owner,
personal subscription, pooling, verification, cost, quota, or capability
constraints. The current HTTP selection path does not yet feed lock state back
into `Evaluate`, but the exported policy contract is unsafe when that planned
integration is enabled.

Minimum Go-level reproduction:

```text
requirement.StreamLocked = true
requirement.LockedRouteID = "route-b"
requirement.TenantID = "tenant-a"
candidate.ID = "route-b"
candidate.TenantID = "tenant-b"
candidate.CredentialKind = "personal_subscription"
Evaluate(...) returns candidate instead of AUTHORIZATION_DENIED/STREAM_INTERRUPTED.
```

Required fix verification: a locked route may preserve routing continuity only
after all immutable security predicates are revalidated. A tenant, owner, or
pooling mismatch must return no selected candidate and produce no grant or
upstream call.

## SEC-004 - P1 - Route lock namespace is global by request ID

Status: Open

Acceptance criteria: AC-003, AC-041

`POST /internal/v1/routes/lock` stores `locks[request_id] = route_id`. Neither
the request body nor the key includes tenant or user identity. A caller with the
shared service token can pre-lock another request ID or cause a cross-tenant
collision.

Minimum reproduction:

```text
1. With the internal token, lock request_id=req_shared to route_attacker.
2. A different tenant locks request_id=req_shared to route_victim.
3. The second call is rejected as "route already locked".
```

Required fix verification: authenticate an owner projection and key locks by at
least tenant, user, and request ID. A lock from another owner must be invisible
and must not affect the victim request.

## Confirmed Controls

| Acceptance | Result | Evidence |
|---|---|---|
| AC-002, AC-038 | Pass by source contract | AES-256-GCM; AAD includes tenant, user, connection, key version; ciphertext fields are not JSON serialized |
| AC-003, AC-004 | Partial | Public connection and receipt reads enforce tenant plus user; internal write boundaries fail SEC-001/002 |
| AC-037 | Pass by source contract | Relay Keys use domain-separated HMAC lookup; digest is hidden; plaintext appears only in create response |
| AC-039 | Partial | 30-second limit, complete binding, GETDEL-style burn, replay rejection; issuance authorization fails SEC-001 |
| AC-040 | Pass by source contract | Exact host allowlist, special/private IP rejection, DNS pinning, proxy disabled, redirects rejected |
| AC-041 | Partial | Object ownership and role checks exist; route lock owner namespace fails SEC-004 |
| AC-042 | Partial | Normal evaluation rejects subscription/pooling; locked path fails SEC-003 |
| AC-048 | Pass by source contract | Wallet and platform pool return fail-closed responses; no balance mutation method exists |

## Execution Notes

- Command: `node .\scripts\security\run-security-qa.mjs`
- No Docker was used.
- Go was not available on `PATH`; the suite therefore uses source-contract tests.
- Live smoke is included but was not run because no service URL was supplied.
  Set `SECURITY_CONTROL_API_URL`, `SECURITY_TRANSPORT_URL`, and the development
  `SECURITY_INTERNAL_TOKEN` at runtime; do not store the token in the repository.
- Release 0 remains blocked until SEC-001 through SEC-003 pass and SEC-004 is
  fixed or explicitly removed from the Release 0 routing surface.
