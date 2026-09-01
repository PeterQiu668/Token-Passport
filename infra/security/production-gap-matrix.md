# Stage 4 Production Gap Matrix

This matrix distinguishes repository-verifiable controls from external
production evidence. A template or dry-run never closes a production gate.

| Control | Local evidence | Production evidence required | Current gate |
|---|---|---|---|
| AC-068 privileged MFA | Existing TOTP, recovery, replay and recent-verification tests | HTTPS MFA E2E for every privileged role, recovery ceremony, operator evidence | BLOCKED_PRODUCTION_E2E |
| AC-078 envelope encryption | Fail-closed policy template and static validation | Approved KMS/Vault, denied-permission test, DB/log plaintext scan, KMS audit log | BLOCKED_KMS |
| AC-079 key rotation | Secret-free version-state dry-run | Online KEK/DEK rotation, bounded dual-read window, revocation and audit evidence | BLOCKED_KMS_ROTATION |
| AC-080 service mTLS | Identity/authorization template and negative-case matrix | Issued short-lived certificates, wrong/expired/revoked certificate tests, workload logs | BLOCKED_MTLS |
| AC-081 secret/SAST/dependency | Local secret scan, Go vet, dependency inventory and optional scanner hooks | Supported SAST/SCA/container scans with Critical/High zero | BLOCKED_SECURITY_SCANNERS |
| AC-081 container/IaC | Pinned-image and hardening-template checks | Signed images, runtime admission policy, image/IaC scan evidence | BLOCKED_PRODUCTION_RUNTIME |
| AC-081 SSRF | Focused HostValidator tests and source assertions | Controlled DNS-rebinding and egress-policy test in staging | BLOCKED_STAGING_ATTACK_TEST |
| AC-081 security headers | Edge header contract and static validation | HTTPS response capture from production edge | BLOCKED_PRODUCTION_EDGE |
| AC-081 penetration test | Scope and evidence requirements documented here | Authorized independent test and tracked remediation report | BLOCKED_PENETRATION_TEST |

No row may be changed to `PASS` without the named external evidence. Reports
must contain finding identifiers and severities, never raw secrets, request
bodies, private keys, session cookies, or provider credentials.
