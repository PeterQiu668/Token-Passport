# Rollback Runbook

## Preconditions

- Named incident/change ID and approver.
- Current and target immutable image digests.
- Target is the last approved release and uses a backward-compatible schema.
- Database migrations have a reviewed compatibility/forward-fix decision.
- Current traffic, error rate, queue depth and ledger state are captured.
- Abort threshold and restore-forward owner are recorded.

## Procedure

1. Generate and review a dry-run with `scripts/ops/rollback-drill.ps1`.
2. Freeze unrelated deployment and configuration changes.
3. Shift a bounded traffic slice to the target digest using the approved
   production deployment system.
4. Verify health, tenant isolation, admission, receipts, SSE completion and no
   unintended paid dispatch.
5. Increase rollback traffic only while error and safety thresholds remain
   acceptable; otherwise abort and restore forward.
6. Preserve deployment events, metrics and approvals.
7. Record the final traffic state and incident commander decision.

The repository script intentionally does not execute a production rollback.
AC-089 remains blocked until this procedure is exercised in the final approved
environment with real notification and deployment systems.
