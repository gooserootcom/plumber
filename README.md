# Plumber by Gooseroot

A self-hosted CI/CD server: one Go binary, one YAML file per pipeline, a React UI built on the
[Gooseroot UI kit](https://brand.mohammedshahid.in/), and access to the Jenkins plugin ecosystem through a built-in **Jenkins bridge**.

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

## Quick start

> **New here?** [docs/USAGE.md](docs/USAGE.md) explains how Plumber works and walks through a full example with screenshots,
> and [docs/video/goose-walkthrough.mp4](docs/video/goose-walkthrough.mp4) shows setup and a first run in 2½ minutes.

```bash
make all                      # builds the UI (web/dist) and bin/goose with the UI embedded
./bin/goose server            # http://localhost:8080 → first visit creates the admin account
```

Or with Docker:

```bash
docker build -t goosecicd/goose .
docker run -d -p 8080:8080 -v goose-data:/data -v /var/run/docker.sock:/var/run/docker.sock goosecicd/goose
```

Run a pipeline locally without a server (copies the current directory as the workspace):

```bash
goose run goose.yml --param target=staging      # or: goose run --job test
goose validate goose.yml
goose import Jenkinsfile > goose.yml
```

### Examples

[`examples/`](examples/) holds ready-made pipelines (a feature tour, Go CI, Docker Hub publishing, tag-driven build-and-deploy over SSH, and one per use case below).
They are embedded in the binary, together with the [`docs/example/demo-app`](docs/example/demo-app) walkthrough, and listed on the
**Docs** page (searchable) and under **New pipeline → From a template → Examples**. **Preview** shows the job graph, parameters and YAML,
and **Use** opens a new pipeline with that example loaded (`/pipelines/new?example=<id>`). To add an example, put a new `*.yml` file in `examples/` and rebuild. Its leading comment becomes
the description. `go test ./examples` checks that every example validates.

## Features

| Area | What you get |
|---|---|
| **Pipelines** | `goose.yml` inline, built in the **visual designer** (no-code canvas: job blocks, click-to-link dependencies, step palette with plugin forms, triggers/params/notifications as forms) or the YAML editor, both kept in sync with live validation; or read from the repo at each run; templates; folders; favourites |
| **Execution** | DAG of jobs (`needs`), parallel by default; `matrix` fan-out; `if:` expressions with `success()/failure()/always()`; approval gates with RBAC; per-step and per-job `retry`/`timeout`; `continue_on_error`; `allow_failure` |
| **Executors** | Shell, or Docker (`image:`) with sidecar `services:` reachable by alias |
| **Data flow** | `$GOOSE_OUTPUT` job outputs → `needs.<job>.outputs.x`; `$GOOSE_ENV` exports between steps; params (string/bool/choice/text/secret) |
| **Results** | Live-streamed ANSI logs split by step (SSE), artifacts, JUnit test reports, caches keyed with `hashFiles()` |
| **Triggers** | Webhooks from GitHub, GitLab, Gitea and Bitbucket (signature-verified, branch/path/tag filters, `[skip ci]`), generic webhook, cron, SCM polling, upstream pipelines, manual, API tokens, re-run |
| **Agents** | Built-in agent plus remote agents (`goose agent`) that connect outbound; label routing via `runs_on`, capacity, leases with auto-requeue |
| **Security** | Users with viewer/developer/maintainer/admin roles, API tokens, AES-256-GCM secrets or Vault / AWS Secrets Manager / GCP Secret Manager references, masked in logs (also base64 and per line), CSRF guard, audit log |
| **AI / MCP** | Built-in Model Context Protocol server (`/mcp`, or `goose mcp` for stdio clients): AI assistants run and diagnose pipelines, wait on runs, approve gates and write goose.yml, scoped to the API token's role. See [docs/guide/mcp.md](docs/guide/mcp.md) |
| **Ops** | Dashboard, **commit statuses on PRs** (GitHub, GitLab, Gitea, Bitbucket; usable as a required check), notifications (Slack/webhook/email on failure/fixed/…), status badges, Prometheus `/api/metrics`, retention pruning, `concurrency` and `cancel_previous` |
| **Plugins** | Built-ins (`checkout`, `docker-build`, `junit`, `upload-artifact`, `slack`, `http`, `ssh`, `terraform`, `ansible`, `sonarqube`, `trivy`), custom manifest plugins (script, image or Jenkins snippet), Jenkins plugins |

## Use cases

| Use case | How | Example |
|---|---|---|
| Continuous Integration | `on: push` / `pull_request` webhooks, SCM polling, `cancel_previous` | [automated-testing](examples/automated-testing.yml) |
| Continuous Delivery | `approval:` gates restricted to users or roles, with a timeout | [release-pipeline](examples/release-pipeline.yml) |
| Continuous Deployment | `uses: ssh` (built-in client: upload files, run a script on many hosts, pinned host keys), `http` deploy hooks | [release-pipeline](examples/release-pipeline.yml) |
| Automated testing | matrix unit tests, `services:` databases, `uses: http` API checks, JUnit `tests:` | [automated-testing](examples/automated-testing.yml) |
| Docker automation | `uses: docker-build` (build/tag/push/login), `uses: trivy` with `scan_type: image` | [release-pipeline](examples/release-pipeline.yml), [docker-publish](examples/docker-publish.yml) |
| Code quality | `uses: sonarqube` (fails on the quality gate), linters as steps, `uses: trivy` (CVEs, secrets, IaC misconfig) | [code-quality](examples/code-quality.yml) |
| Scheduled tasks | `on: cron` (several schedules), `checkout: false`, artifacts for backups, `notify:` | [scheduled-maintenance](examples/scheduled-maintenance.yml) |
| Infrastructure automation | `uses: terraform` (`plan` sets `has_changes` and uploads `tfplan.txt`; `apply` exports Terraform outputs), `uses: ansible` | [infrastructure](examples/infrastructure.yml) |

`terraform`, `ansible`, `sonarqube` and `trivy` use the binary on the agent when the job runs on the shell executor and it is installed.
Otherwise they run in the official image (`hashicorp/terraform`, `alpine/ansible`, `sonarsource/sonar-scanner-cli`, `aquasec/trivy`); override it with `with: { image: … }`.

## Jenkins plugin compatibility

Jenkins plugins are JARs that need the Jenkins runtime, so Plumber doesn't load them itself. It uses a Jenkins controller as a **plugin host**:

- **Managed mode:** Plumber starts `jenkins/jenkins:lts` in Docker (bound to 127.0.0.1) with an admin account and the Pipeline plugins, and mounts the agent work directory at the same path.
- **External mode:** point it at an existing Jenkins (URL, user, API token, optional path mapping and node label).

A `uses: jenkins` step becomes a short-lived Pipeline job that runs on the Plumber job's workspace. Its console streams into the Plumber log, and SUCCESS/UNSTABLE/FAILURE decides the step:

```yaml
- uses: jenkins/junit                 # one plugin step, `with:` → named arguments
  with: { testResults: "reports/*.xml" }
- uses: jenkins                       # any Pipeline snippet
  with:
    plugins: [warnings-ng]            # verified as installed before running
    script: recordIssues tools: [eslint(pattern: 'eslint.xml')]
```

**Plugins → Jenkins bridge** lets you search the live Jenkins update center (1,900+ plugins), install and uninstall plugins, and restart the controller.
**New pipeline → Import Jenkinsfile** (or `goose import`) converts declarative pipelines: stages → jobs, `parallel` → sibling jobs, `when` → `if`, `input` → approvals,
`post` → `always()/failure()` jobs, `credentials()` → secrets. Every non-shell step is kept as a bridge step.

Limitations: workspace sharing needs the controller to see the agent's filesystem (true for the built-in agent in managed mode). Remote agents can still run bridge
steps, but those steps see the controller's own workspace. Scripted (non-declarative) Jenkinsfiles aren't converted; wrap them in a `uses: jenkins` step.

## Architecture

```
cmd/goose            single binary: server | agent | run | validate | import
internal/pipeline    goose.yml model, validation, DAG, matrix, expressions, Jenkinsfile importer
internal/engine      triggers, planning, scheduler, approvals, leases, notifications, commit statuses, cron/poll
internal/runner      job execution: checkout, cache, shell/docker executors, plugins, artifacts, JUnit
internal/jenkins     bridge client, managed controller, update-center catalogue
internal/api         REST + SSE + webhooks + badges; serves the embedded UI
internal/agent       remote agent (HTTP long-poll protocol)
internal/store       SQLite (pure Go, no CGO) with migrations
web/                 React + Vite + TypeScript UI using the Gooseroot kit (vendored in web/src/brand)
```

Data lives in `--data` (default `./goose-data`): `goose.db`, `master.key` (or set `GOOSE_MASTER_KEY`), logs, artifacts and job workspaces.

## Configuration

| Flag / env | Default | |
|---|---|---|
| `--addr` / `GOOSE_ADDR` | `:8080` | listen address |
| `--data` / `GOOSE_DATA` | `./goose-data` | data directory |
| `--url` / `GOOSE_URL` | | external URL for links and webhooks |
| `--builtin-capacity` | `4` | parallel jobs on the built-in agent (0 = off) |
| `GOOSE_ADMIN_USER` / `GOOSE_ADMIN_PASSWORD` | | create an admin on first start |
| `GOOSE_MASTER_KEY` | | secret encryption key (else `master.key` is generated) |
| `VAULT_*`, `AWS_*`, `GOOGLE_*` | | credentials for external secret managers (see [docs/USAGE.md](docs/USAGE.md#external-secret-managers)) |
| `GOOSE_SECRETS_CACHE_TTL` | `5m` | cache for externally fetched secret values |

The full `goose.yml` reference is in the UI under **Docs** (also see `examples/goose.yml`).

## Development

```bash
make dev     # API on :8080 and Vite on :5173 with hot reload (admin / admin1234)
make test    # Go tests (engine end-to-end, Jenkins bridge protocol, parser/importer) and TS type-check
```
