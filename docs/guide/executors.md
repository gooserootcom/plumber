---
title: Executors & containers
section: running
order: 10
summary: Run steps in the agent's shell or in a Docker container, with sidecar services.
---

## Shell executor

Without `image:`, steps run directly on the agent in a fresh workspace directory, using the tools
installed on that machine. It's fast and suits trusted repositories and self-managed agents.

```yaml
jobs:
  build:
    runs_on: [macos]
    steps: [xcodebuild -scheme App build]
```

## Docker executor

With `image:`, the job runs in a container. The workspace is mounted into it, and every step runs
in that same container, so files and installed packages carry over between steps.

```yaml
defaults:
  image: node:22          # every job
jobs:
  test:
    image: node:22-alpine # this job
    steps: [npm ci, npm test]
```

The agent needs access to Docker. Agents that have it get the `docker` label automatically, so
`runs_on: [docker]` sends a job only to them. When Plumber itself runs in Docker, mount
`/var/run/docker.sock` (see [Deploying Plumber](/docs/deployment)).

## Services

Sidecar containers such as databases and caches start before the steps and are reachable by their
`alias` as a hostname:

```yaml
jobs:
  test:
    image: python:3.12
    services:
      - { image: postgres:16, alias: db, env: { POSTGRES_PASSWORD: pw } }
      - { image: redis:7, alias: cache }
    env:
      DATABASE_URL: postgres://postgres:pw@db:5432/postgres
    steps: [pip install -r requirements.txt, pytest]
```

Services need the Docker executor. They are removed when the job ends.

## Shells and working directory

- `shell:` picks the interpreter for `run:` scripts: `bash` (default, with `-eo pipefail`), `sh`,
  `pwsh`, `python`. Set it on a job or in `defaults`.
- `workdir:` on a job or step runs commands in a subdirectory of the workspace.
- `checkout: false` skips cloning, for jobs that only call APIs or deploy artifacts.

## Security note

Mounting the Docker socket gives jobs control of the host's Docker, which amounts to root on that
host. Run untrusted code (for example pull requests from forks) on dedicated agents with labels,
and keep production credentials in pipeline-scoped [secrets](/docs/secrets).
