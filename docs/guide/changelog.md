---
title: What's new
section: reference
order: 90
summary: New features and notable fixes, newest first.
---

## Unreleased

### New

- **Storage cleanup.** Each agent removes job caches unused for 14 days, workspaces left by a
  crash, and, after 7 days, images built by `docker-build` plus dangling layers and build cache.
  Artifacts can expire by age or a total size limit. **Settings → Storage** shows disk usage per
  agent and cleans artifacts, caches and Docker by hand. → [Storage & cleanup](/docs/storage)
- **Variables.** Plain, non-secret configuration values, global or per pipeline (the pipeline value
  wins), read as `${{ vars.NAME }}` in steps, env and `if:` conditions. → [Variables](/docs/variables)
- **AI assistants over MCP.** A built-in Model Context Protocol server at `/mcp` (and `goose mcp`
  for stdio clients) lets Claude, Cursor, VS Code and other agents run pipelines, diagnose failures
  from logs, approve gates and edit goose.yml, within the token owner's role. → [AI assistants (MCP)](/docs/mcp)
- **Parallel steps.** Run several steps of one job at the same time in its shared workspace, with
  optional `fail_fast`. Each step keeps its own log section. → [Parallel steps](/docs/parallel-steps)
- **Schedules with timezones.** `on.timezone` and per-entry `timezone`, plus `branch` and `params`
  for each schedule. The Triggers tab shows the next fire times. → [Schedules](/docs/schedules)
- **Catch-up for missed schedules.** `catch_up: true` runs a schedule once after the server was down
  across its slot.
- **Flaky test detection and quarantine.** The pipeline's **Test health** tab lists tests that passed
  and failed on the same commit or keep flipping. Quarantined tests keep running, but their failures
  no longer fail the job. → [Flaky tests](/docs/test-reports#flaky-tests)
- **Commit status on pull requests** for GitHub, GitLab, Gitea/Forgejo and Bitbucket.
  → [Commit status](/docs/commit-status)
- **External secret managers:** HashiCorp Vault, AWS Secrets Manager and GCP Secret Manager.
  → [Secrets](/docs/secrets#external-secret-managers)
- **Notification rules** for Slack, Discord, Microsoft Teams, webhooks and email.
  → [Notifications](/docs/notifications)
- **In-app documentation.** This guide, with search, sections and page navigation.

### Fixed

- Deleting a pipeline now also deletes its pipeline-scoped secrets. Previously they stayed in the
  database.
- `approval.timeout` is now enforced: a gate nobody decides on fails after the timeout and frees its
  concurrency slot. Expiry is recorded in the audit log.
- `on.poll: 5m` (an interval) now works. Previously only cron expressions were accepted and an
  interval silently disabled polling.
- Invalid cron expressions and timezones are rejected when a pipeline is saved, instead of being
  ignored at runtime.
