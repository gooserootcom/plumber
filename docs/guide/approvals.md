---
title: Approval gates
section: pipelines
order: 90
summary: Pause a job until an authorised person approves it, with optional expiry.
---

```yaml
jobs:
  deploy:
    needs: build
    approval:
      message: "Ship v${{ needs.build.outputs.version }} to production?"
      approvers: [maintainer, alice]   # roles or usernames
      timeout: 24h                     # reject automatically after 24 hours
    steps: [./deploy.sh]
```

When the job's dependencies are done and its `if:` holds, it stops in the **waiting** state instead
of being queued. The run shows **Awaiting approval**, the header counts pending approvals, and the
run page shows the message with **Approve** and **Reject** buttons and an optional comment.

## Who can approve

| `approvers` | Who may decide |
|---|---|
| not set | Any developer, maintainer or admin (not viewers) |
| a role (`maintainer`) | Users with that role **or higher** |
| a username (`alice`) | That user |

Admins can always approve. The decision and comment appear in the job log (`✔ Approved by alice:
lgtm`), and approvals are recorded in the audit log.

## Rejecting and expiring

- **Reject** fails the job with the reason `rejected by <user>`. Jobs that need it are skipped
  unless their `if:` uses `failure()` or `always()`.
- With `timeout`, a gate nobody decides on fails after that long with `approval timed out after
  24h`. This keeps forgotten runs from holding a [concurrency](/docs/concurrency) slot forever.
  The clock starts when the job begins waiting.

## Patterns

Approve only production:

```yaml
deploy:
  if: params.target == 'production'
  approval: { message: Deploy to production? }
```

Notify someone when a gate opens: use [notifications](/docs/notifications), or a job with
`uses: slack` that runs before the gate.
