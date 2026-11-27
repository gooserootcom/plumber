---
title: What is Plumber?
section: start
order: 10
summary: A self-hosted CI/CD server in one binary, and what happens during a run.
---

Plumber is a self-hosted CI/CD server. One Go binary, `goose`, holds the server, the web UI, a
build agent and a command line tool. You describe a pipeline in one YAML file, `goose.yml`, and
Plumber turns it into a graph of jobs that run on agents.

```yaml
jobs:
  test:
    steps: [npm ci, npm test]
  deploy:
    needs: test
    if: branch == 'main'
    approval: { message: Ship it? }
    steps: [./deploy.sh]
```

## Why teams pick it

- **Nothing else to run.** Plumber needs no external database, queue or Java runtime. State lives in
  SQLite inside a data directory you can back up by copying it.
- **Familiar syntax.** `needs`, `matrix`, `if: failure()`, job outputs and service containers work
  the way you expect if you have used GitHub Actions or GitLab CI.
- **Jenkins without the upkeep.** The [Jenkins bridge](/docs/jenkins) runs any of the 1,900+ Jenkins
  plugins as a step, and the importer converts declarative Jenkinsfiles.
- **Two editors, one file.** Edit pipelines in the visual designer or as YAML. Both stay in sync.
- **Batteries included.** Approvals, test reports, artifacts, caches, notifications, commit status
  on pull requests, an audit log and Prometheus metrics are built in.

## How a run works

```
           ┌─────────────── goose server ────────────────┐
 webhook ─▶│  API + UI ─▶ engine (triggers, planning,    │
 cron    ─▶│             scheduler, approvals)           │
 manual  ─▶│                    │            SQLite store │
           │                    ▼                         │
           │   built-in agent   ◀── job leases ──▶ remote agents
           └────────────────────┬────────────────────────┘
                                ▼
                 runner: checkout → steps (shell or Docker) → tests, artifacts, cache
```

1. **Trigger.** A webhook push, a schedule, SCM polling, another pipeline finishing, the API or the
   **Run pipeline** button starts a run. See [Triggers](/docs/triggers).
2. **Plan.** The engine reads `goose.yml`, expands `matrix` jobs and builds the dependency graph
   from `needs`.
3. **Schedule.** Jobs whose dependencies are done are leased to an agent whose labels match
   `runs_on`. If an agent disappears, its lease expires and the job is requeued.
4. **Execute.** The agent checks out the repository into a fresh workspace and runs each step in a
   shell, or in a container when the job sets `image:`. Logs stream live and secrets are masked.
5. **Collect.** Test reports, artifacts, caches and job outputs are saved for later jobs and the UI.
6. **Gate and report.** Approval gates wait for a person. When the run finishes, notifications,
   badges and the commit status on the Git host update.

## Where to go next

- [Quick start](/docs/quick-start): install the server and sign in.
- [Your first pipeline](/docs/first-pipeline): a guided example with tests, artifacts and an approval.
- [Core concepts](/docs/concepts): the vocabulary used throughout these docs.
