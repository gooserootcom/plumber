---
title: The goose.yml file
section: pipelines
order: 10
summary: Structure of a pipeline file, where it lives, and the ways to create one.
---

A pipeline is one YAML file. Only `jobs` and each job's `steps` are required:

```yaml
jobs:
  test:
    steps:
      - npm ci
      - npm test
```

## Top-level keys

| Key | Purpose | Page |
|---|---|---|
| `name` | Display name | |
| `on` | What starts a run | [Triggers](/docs/triggers), [Schedules](/docs/schedules) |
| `params` | Inputs asked for when a run starts | [Parameters](/docs/parameters) |
| `env` | Environment variables for every job | [Passing data](/docs/data-flow) |
| `defaults` | `image`, `runs_on`, `timeout`, `retry`, `shell` for every job | [Jobs and steps](/docs/jobs-and-steps) |
| `jobs` | The work, keyed by job id | [Jobs and steps](/docs/jobs-and-steps) |
| `notify` | Slack, webhook or email when a run finishes | [Notifications](/docs/notifications) |
| `commit_status` | Report results to the Git host | [Commit status](/docs/commit-status) |
| `concurrency`, `cancel_previous` | Limit simultaneous runs | [Concurrency](/docs/concurrency) |

Unknown keys are rejected with the line number, so typos don't pass silently. The complete annotated
file is on the [goose.yml reference](/docs/reference) page.

## Where the file lives

| Config source | How it works |
|---|---|
| **Repository** | Plumber reads `goose.yml` (or another **Config path**) from the commit being built. Changing the pipeline is a commit; branches can carry their own version. |
| **Inline** | The file is stored in Plumber and edited in the pipeline's **Configuration** tab. A repository URL is still optional, for checkout. |

Each run stores the exact configuration it executed, so **Re-run** and the run's **Configuration**
tab always reflect what actually ran.

## Ways to create a pipeline

**New pipeline** offers four starting points:

| Tab | Use it when |
|---|---|
| **Design visually** | You want a no-code canvas: job blocks, click-to-link dependencies and a step palette with forms. The **YAML** toggle shows the same pipeline as text; both stay in sync with live validation. |
| **From a template** | You want a starter (Node.js, Go, Docker image, deploy…) or one of the bundled [examples](/docs/examples). |
| **Import Jenkinsfile** | You are migrating a declarative Jenkinsfile. See [Jenkins bridge](/docs/jenkins). |
| **goose.yml in repository** | The pipeline should live with the code. |

## Validate before you push

```bash
goose validate goose.yml
# ✔ goose.yml is valid: 4 job(s), order: lint → test → build → deploy
```

The editor validates as you type, and `POST /api/validate` does the same for scripts and editors.
