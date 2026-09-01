# Stage 4 Production Security Templates

These files are deployment contracts, not production activation evidence.
They intentionally contain references only. They do not contain credentials,
certificate material, private keys, or provider tokens.

## Files

- `envelope-encryption.template.yaml`: fail-closed KMS/Vault envelope contract.
- `mtls-policy.template.yaml`: service identity and authorization matrix.
- `security-headers.template.yaml`: required public-edge response headers.
- `container-hardening.compose.template.yaml`: production container controls.
- `production-gap-matrix.md`: evidence required before Stage 4 can close.

The templates are validated by:

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\security\invoke-stage4-security-gate.ps1
```

Production operators must bind references to an approved KMS/Vault, CA,
certificate issuer, edge gateway, and vulnerability scanner outside Git.
Missing or unavailable dependencies must fail closed.
