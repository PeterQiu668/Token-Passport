# Release 0 Security QA

Run the source-contract suite without Go or Docker:

```powershell
node .\scripts\security\run-security-qa.mjs
```

Run the same suite against already-started services:

```powershell
$env:SECURITY_CONTROL_API_URL = "http://127.0.0.1:8081"
$env:SECURITY_TRANSPORT_URL = "http://127.0.0.1:8083"
$env:SECURITY_INTERNAL_TOKEN = "<development internal token>"
node .\scripts\security\run-security-qa.mjs
```

The runner never starts Docker or writes credentials to disk. Live tests create
only ephemeral demo sessions, one Relay Key, one mock connection, and test
receipts in the in-memory Release 0 control service.
