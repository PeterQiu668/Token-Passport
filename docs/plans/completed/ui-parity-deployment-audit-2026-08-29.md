# UI Parity Deployment Audit

## Outcome

Reconcile source, built artifacts, the running `13000` container, and Docker Hub
connectivity for A3/A4/A5/A7/D1/D4. If image resolution works, rebuild and
deploy the complete Release 0 stack, then verify the running UI and APIs.

## Acceptance

- Each requested item has source and running-artifact evidence.
- Docker Hub recovery is tested through Docker, not inferred from a web page.
- A full image replacement is performed only if every required image builds.
- The running `13000` UI is checked after deployment; old containers are not
  presented as new evidence.
- Failures remain explicit and do not weaken BYOK, free-only, or proposal-only
  boundaries.

## Status

- [x] Read project instructions, parity prompt, and prior verification record.
- [x] Compare source and local `dist` against A3/A4/A5/A7/D1/D4.
- [x] Compare the pre-restart running `13000` artifact and API surface.
- [x] Test Docker Hub and perform the bounded rebuild/deploy attempt.
- [x] Run local regressions, deployed-artifact checks, self-review, and document the result.
- [x] Restore Docker Engine, deploy the Control receipt fix, and rerun the runtime release/browser gate.

## Audit Evidence

- A3/A4/A5/A7/D1/D4 are present in `apps/web/src/main.ts` and the rebuilt
  `apps/web/dist/main.js`. The old Provider array, sample totals, and fixed
  `mock-free/deepseek-r1` / `paid-baseline` route markers are absent.
- The original `13000` container was stale. After rebuilding and replacing Web,
  Gateway, Control and Policy, the deployed static fingerprint briefly passed:
  scenario view, server catalog, textarea Copilot and server route evaluation
  were present, while all legacy markers were absent.
- Docker Hub registry access recovered during the audit: real pulls of
  `alpine:3.22` and `docker/dockerfile:1` completed with digests. This is distinct
  from the later Docker Desktop Engine failure.
- Runtime image review found and fixed missing Web imports in the final image.
  The image now copies `server.mjs`, `secure-server.mjs` and `auth.mjs`, with a
  smoke assertion covering all three.
- Quick Release Gate report
  `output/release-gate/release0-quick-20260829-002033.json` passed every stage
  except protocol E2E. The failed request exposed a real Gob persistence defect
  for nested receipt evidence maps; `gob.Register(map[string]any{})` and
  `TestReceiptGobSupportsNestedEvidenceMaps` now cover it locally.
- Current local verification passes: all Go tests and vet, four JSON contracts,
  Web auth/static/secure-bridge/layout tests, build, stale-marker scan and secret
  scan. Security QA in the deployed-gate run passed 14/14.

## Resolved Runtime Gate

- Docker Engine recovered after one bounded normal restart; PostgreSQL and Redis
  named volumes remained intact.
- Docker's roughly 2 GiB memory ceiling still killed the containerized Go linker.
  `scripts/build-control-image-local.ps1` now performs the tested Linux cross-build
  with the project Go runtime and creates the same scratch runtime image.
- Control image `sha256:3e687d8cf219...` contains the receipt Gob fix. All eight
  Compose services are running and `http://127.0.0.1:13000/` is available.
- Quick Release Gate passed, including protocol E2E and security QA. Evidence:
  `output/release-gate/release0-quick-20260829-104113.json`.
- Browser acceptance passed login, ten-item server catalog, eight scenarios,
  Policy-selected/fallback/rejected explanations, conversational Copilot and a
  390x844 viewport without page-level horizontal overflow or console errors.
- A separate trial Owner keeps historical test evidence out of the user's initial
  view: 0 connections, 0 receipts, 10 catalog aliases and tenant admin access.

The local Release 0 trial gate is complete. Formal capacity, real-provider and
production security/compliance gates remain tracked in the P0 closeout plan and
are not implied by this completion.