---
title: Notifications
section: integrations
order: 20
summary: Send run events to Slack, Discord, Microsoft Teams, a webhook or email, server-wide or per pipeline.
---

Plumber can tell people when something happens to a run. There are two ways to set it up, and both
use the same events and channels:

- **Notification rules** under **Settings → Notifications** (admins). A rule covers every pipeline,
  or only the ones you name. This is the easiest way to send, say, every production failure to `#ops`.
- A **`notify:` block** in a pipeline's `goose.yml`. It is versioned with the pipeline and only
  applies to that pipeline.

## Events

| Event | Sent when |
|---|---|
| `started` | A run leaves the queue and begins executing (once per run) |
| `approval` | A job reaches an approval gate and is waiting for someone (alias `waiting`) |
| `success` | A run finishes successfully |
| `failure` | A run fails (alias `failed`) |
| `fixed` | A run succeeds after the previous run failed |
| `changed` | A run's result differs from the previous run's (success ↔ failure) |
| `cancelled` | A run is cancelled |
| `always` | Every finished run, whatever the result |

When you don't list any events, the default is `failure` and `fixed`: you hear when something
breaks and when it recovers, and nothing in between.

## Channels

| Channel | Target |
|---|---|
| Slack | An [incoming webhook](https://api.slack.com/messaging/webhooks) URL |
| Discord | A channel webhook URL (*Channel settings → Integrations → Webhooks*) |
| Microsoft Teams | An incoming webhook URL (a `MessageCard` is posted) |
| Webhook | Any URL. Receives `POST {"event": "run.<started|waiting|finished>", "run": {...}}` as JSON |
| Email | One or more addresses. Needs SMTP under **Settings → General** |

Webhook URLs are credentials, so keep them in a secret and reference it, for example
`${{ secrets.SLACK_WEBHOOK }}`. Rules resolve **global** secrets; a `notify:` block also sees the
pipeline's own secrets. Rules are stored encrypted with the server's master key.

## Notification rules

Open **Settings → Notifications** and choose **Add rule**:

1. Give it a name and pick a channel.
2. Enter the target URL or email addresses.
3. Pick the events.
4. Optionally limit it to some **pipelines** (names or globs such as `api-*`) and **branches**
   (`main`, `release/*`). Prefix a pattern with `!` to exclude it. Empty means all.
5. Use **Send test** to post a sample message before saving.

A rule can be paused with its switch without deleting it.

## Per-pipeline `notify:`

```yaml
notify:
  - slack: ${{ secrets.SLACK_WEBHOOK }}
    on: [failure, fixed]
  - teams: ${{ secrets.TEAMS_WEBHOOK }}
    on: [approval]               # ping approvers when a gate opens
  - discord: ${{ secrets.DISCORD_WEBHOOK }}
    on: [started, success, failure]
  - webhook: https://example.com/plumber-events
    on: [always]
  - email: [lead@example.com, qa@example.com]
    on: [failure]
```

Each entry uses one channel key (`slack`, `discord`, `teams`, `webhook` or `email`) plus an optional
`on:` list.

## When delivery fails

Notifications never fail a run. If a channel rejects a message (a wrong URL, SMTP down), the
failure is logged and recorded in **Settings → Audit log** as `notify.failed`, with the rule or
pipeline entry that caused it.
