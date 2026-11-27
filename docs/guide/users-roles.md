---
title: Users, roles & tokens
section: admin
order: 20
summary: The four roles and what each may do, API tokens and the audit log.
---

## Roles

Each user has one role. Higher roles include everything below them.

| Role | Can |
|---|---|
| **viewer** | See pipelines, runs, logs, tests, artifacts and agents |
| **developer** | Start, cancel and re-run runs; approve gates that don't name specific approvers |
| **maintainer** | Create, edit and delete pipelines; manage secrets, custom plugins, the Jenkins bridge and test quarantine |
| **admin** | Manage users, server settings, notification rules, agents and the audit log; always allowed to approve |

Admins manage accounts under **Settings → Users & roles**. Disabled users can't sign in, and their
API tokens stop working.

## API tokens

Each user creates personal tokens under **Profile → API tokens**. A token acts with its owner's
role. Send it as a bearer token:

```bash
curl -H "Authorization: Bearer $GOOSE_TOKEN" https://ci.example.com/api/pipelines
```

Runs started with a token show the trigger `api`. Use a dedicated user (for example `ci-bot` with
the developer role) for automation, so its access can be limited and revoked on its own.

## Audit log

**Settings → Audit log** (admin) records who did what: sign-ins, user and token changes, pipeline,
secret and plugin changes, approvals and rejections (with comments), expired approval gates, test quarantines, agent
changes, settings changes, and failed commit status or notification deliveries.
