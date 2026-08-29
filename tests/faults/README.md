# Release 0 fault acceptance

This package executes the public Gateway fault contract against a running local
development stack. It never stores or prints the Relay Key.

Required environment variables:

- `PASSPORT_FAULT_GATEWAY_URL`, for example `http://127.0.0.1:18080`
- `PASSPORT_FAULT_RELAY_KEY`, an owner-scoped local test Relay Key
- `PASSPORT_FAULT_TOKEN`, matching the Gateway development fault token

Run with the project-local toolchain:

```powershell
.\.tools\go\bin\go.exe test -v .\tests\faults
```

The live suite is skipped when the three variables are absent. Fault injection
must remain disabled outside `PASSPORT_ENV=development`.
