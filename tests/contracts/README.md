# Release 0 Protocol Contract QA

This directory owns executable acceptance coverage for AC-030 through AC-036.
It does not patch production code.

## Test layers

- `protocol-source-audit.test.mjs` is an immediate, dependency-free contract
  audit. It validates fixtures and checks that the current gateway and transport
  have explicit lossless mappings and stream state guards.
- `gateway_protocol_overlay.gotest` directly tests unexported gateway
  normalize/render functions through Go's `-overlay` mechanism.
- `transport_protocol_overlay.gotest` directly tests unexported transport
  mapping and upstream stream conversion through the same mechanism.
- `../fixtures/*.json` are protocol and canonical event replay cases.

## Run

From the repository root:

```powershell
node --test .\tests\contracts\protocol-source-audit.test.mjs
node .\tests\contracts\run-go-overlay.mjs
```

The Go runner creates overlay manifests in the operating-system temporary
directory, runs the tests as members of the production packages, and deletes
the manifests. It never writes into `services/**`.

Current Release 0 blockers are recorded in `FINDINGS.md`. A red contract test
is intentional until the corresponding production owner fixes the behavior;
do not weaken the assertion to obtain a green build.
