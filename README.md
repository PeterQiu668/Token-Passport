# Free Token Passport

Release 0 implementation of a user-owned BYOK, free-capacity-first intelligent
LLM relay. The high-fidelity V4 prototype remains the product reference while
production services are built under `services/` and `apps/`.

Start with [the project index](docs/INDEX.md). The current prototype is a
non-production interface demonstration. It contains no real credentials and
does not call a model provider.

## View The Prototype

Run from this project directory:

```powershell
python -m http.server 8765 --bind 127.0.0.1
```

Then open `http://127.0.0.1:8765/src/prototype-v4.html`.

After `npm run build` in `apps/web`, the static console is also available at
`http://127.0.0.1:8765/apps/web/dist/`. The Compose version at
`http://127.0.0.1:13000` additionally enables the local Mock connection,
Relay Key, protocol-call and receipt bridge.

The V4 prototype includes 14 interactive views: private capacity, provider
Registry, OpenAI/Anthropic protocol conversion, intelligent routing, API
playground, receipts, team/RBAC, operations, security, Capacity Scout and
release gates. Wallet, public registration and platform pools are explicitly
locked in Release 0.

## Release 0 Development

Prerequisites: Docker Desktop and PowerShell. Go runs in a pinned container, so
no host Go installation is required.

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\dev.ps1 init
powershell -ExecutionPolicy Bypass -File .\scripts\dev.ps1 contracts
powershell -ExecutionPolicy Bypass -File .\scripts\dev.ps1 test
powershell -ExecutionPolicy Bypass -File .\scripts\dev.ps1 up
powershell -ExecutionPolicy Bypass -File .\scripts\dev.ps1 smoke
powershell -ExecutionPolicy Bypass -File .\scripts\dev.ps1 e2e
```

An official project-local Go 1.27 toolchain may be placed under `.tools/go`
for host-side `go test` and `go vet`; `.tools` is ignored by Git and Docker.

Default local endpoints are `http://127.0.0.1:18080` for the Gateway and
`http://127.0.0.1:13000` for the Web console. Internal acceptance endpoints
bind to localhost only on ports `18081` through `18083`.
### Local invite login

The Web console is closed until at least one invite user is configured. Generate
an entry without storing the plaintext password in the repository:

```powershell
$password = Read-Host "Invite password"
$password | node .\apps\web\scripts\create-auth-user.mjs --email owner@example.com --role owner --tenant-id 00000000-0000-4000-8000-000000000001 --user-id 00000000-0000-4000-8000-000000000002 --display-name "Local Owner"
Remove-Variable password
```

Place the emitted `PASSPORT_WEB_AUTH_USERS_B64=...` line in the local `.env`.
The value contains identity metadata and a PBKDF2 password hash, not the
plaintext password. Additional users can be appended by exporting the existing
value before rerunning the generator. Production user directory, MFA and
Redis-backed Web sessions remain Go-Live gates.

Release 0 defaults to mock providers, `free_only=true`, no wallet, no platform
pool and no consumer OAuth. Real provider credentials must only be supplied
through local environment configuration and must never be committed.

The control service uses PostgreSQL for durable runtime state and Redis for
atomic quota reservations. Local restart, quota-race and Redis fail-closed
tests exist; the formal 4 vCPU/8GB ten-minute load contract and production
KMS/MFA deployment remain release blockers.
