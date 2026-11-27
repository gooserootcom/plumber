---
title: Concurrency & cancellation
section: pipelines
order: 120
summary: Limit simultaneous runs, supersede older runs, cancel runs and handle timeouts.
---

## Limit simultaneous runs

```yaml
concurrency: 1      # one run of this pipeline at a time
```

Extra runs stay **queued** and start, oldest first, as slots free up. A run waiting at an
[approval gate](/docs/approvals) still holds its slot; give gates a `timeout` so a forgotten run
doesn't block the queue.

## Cancel superseded runs

```yaml
cancel_previous: true
```

When a new run starts, older queued, running or waiting runs **on the same branch** are cancelled
with the reason *superseded by a newer run*. This is ideal for pull requests, where only the latest
push matters.

## Cancelling by hand

**Cancel** on a run (developer role and above) stops it: queued and waiting jobs are cancelled at
once, and running jobs stop within a few seconds when their agent's next heartbeat sees the
cancellation. Steps with `if: cancelled()` or `if: always()` can still clean up.

## Timeouts

| Setting | Default | Effect |
|---|---|---|
| Job `timeout` | 60m (or `defaults.timeout`) | The job fails with *job timed out after …* |
| Step `timeout` | none | The step fails; `retry` and `continue_on_error` apply |
| Approval `timeout` | none | The gate fails with *approval timed out after …* |

## Agent failures

If an agent stops sending heartbeats for 90 seconds, its jobs are requeued (counting as an attempt
when the job has `retry`) or failed with *lost contact with agent*. See [Agents](/docs/agents).
