---
title: Troubleshooting
section: admin
order: 40
summary: Fixes for the most common problems with runs, webhooks, agents and secrets.
---

| Symptom | Check |
|---|---|
| Run fails at **Checkout** | The repository URL and branch are right, and the **Credential** secret holds a valid token or key for private repositories |
| "Could not load configuration" on a repository pipeline | `goose.yml` exists at the **Config path** on that branch. Run `goose validate` locally |
| A pipeline is rejected when saved | The message names the line or entry, e.g. `on.cron[1]: invalid schedule`. See [The goose.yml file](/docs/pipeline-file) |
| Webhook doesn't start runs | The Git host can reach `--url`, the secret matches, the branch matches `on.push.branches`, and the commit message has no `[skip ci]`. The Git host's webhook page shows Plumber's response, which explains ignored events |
| Job stays **Queued** | An online agent has every label in `runs_on` and free capacity (see [Agents](/docs/agents)). Also check `concurrency` |
| Run stays **Awaiting approval** | Someone with the right role must approve it. Set `approval.timeout` so forgotten gates expire |
| `image:` jobs fail | The agent can reach Docker (mount `/var/run/docker.sock` when Plumber runs in Docker) |
| A schedule didn't run | The pipeline isn't paused; the **Triggers** tab shows the next fire times in the schedule's timezone. Add `catch_up: true` if the server may be down at that time |
| No ✅/❌ on pull requests | See [Commit status](/docs/commit-status); errors are in the audit log as `commit_status.failed` |
| Secrets unreadable after moving servers | Copy `master.key` along with `goose.db`, or set the same `GOOSE_MASTER_KEY` |
| Run fails with `secret X (vault:…)` | The server has credentials for that provider (Secrets page → External secret managers) and its policy or IAM role can read the path |
| Live logs freeze behind a proxy | Disable response buffering for `/api/` (nginx: `proxy_buffering off;`) |

## Getting more detail

- Start the server with `--log-level debug`.
- **Re-run** a failed run to retry with the same commit, parameters and configuration.
- Reproduce on your machine with [`goose run`](/docs/local-runs).
