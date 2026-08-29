# Token Passport Web Console

Dependency-free Release 0 console. The TypeScript source is intentionally a
browser-compatible subset and is copied to JavaScript by the local build script.

```powershell
npm run smoke
npm run dev
```

The UI defaults to mock mode, identifies all business values as mock, scopes
receipts to the current user and exposes no wallet, payment, platform-pool or
consumer-subscription execution path.
