---
title: REST API & metrics
section: admin
order: 30
summary: Automate Plumber over HTTP, stream events, and scrape Prometheus metrics.
---

Everything the UI does goes through a JSON API under `/api`. Authenticate with an
[API token](/docs/users-roles#api-tokens): `Authorization: Bearer <token>`.

## Common endpoints

| Method and path | Purpose | Role |
|---|---|---|
| `GET /api/pipelines` | List pipelines with their last run and health | viewer |
| `GET /api/pipelines/{id}` | One pipeline, its triggers and schedules | viewer |
| `POST /api/pipelines/{id}/run` | Start a run: `{"branch","tag","commit","params"}` | developer |
| `GET /api/runs?status=failed,cancelled&branch=main&limit=50` | List recent runs (`before=<id>` pages back) | viewer |
| `GET /api/pipelines/{id}/runs` | Runs of one pipeline | viewer |
| `GET /api/runs/{id}` | A run with its jobs and steps | viewer |
| `POST /api/runs/{id}/cancel`, `/rerun` | Cancel or re-run | developer |
| `POST /api/jobs/{id}/approve` | `{"approve": true, "comment": "lgtm"}` | developer |
| `GET /api/jobs/{id}/log` | A job's log (`?offset=` for the rest, `?download=1`) | viewer |
| `GET /api/runs/{id}/tests` | Test results of a run | viewer |
| `GET /api/pipelines/{id}/test-health` | Flaky and quarantined tests | viewer |
| `POST`, `DELETE /api/pipelines/{id}/quarantine` | Quarantine or release a test | maintainer |
| `POST /api/validate` | Validate a goose.yml body | viewer |
| `POST /api/pipelines`, `PUT /api/pipelines/{id}` | Create or update a pipeline | maintainer |
| `POST /api/secrets` | Create or update a secret | maintainer |
| `GET /api/variables`, `POST /api/variables`, `DELETE /api/variables/{id}` | List, create or update, and delete [variables](/docs/variables) | maintainer |
| `GET /api/storage` | Disk usage of the server and each agent, and the cleanup policy | admin |
| `POST /api/storage/clean` | `{"artifacts": true, "artifacts_older_than_days": 30, "agent": {"caches", "tool_caches", "workspaces", "docker", "docker_all"}, "agent_ids": []}` ([Storage](/docs/storage)) | admin |

`GET /api/events` is a server-sent events stream of run and job changes, and
`GET /api/jobs/{id}/stream` streams one job's log live.

For AI assistants and agents, `POST /mcp` offers the same operations as Model Context Protocol
tools. See [AI assistants (MCP)](/docs/mcp).

## Webhooks and badges

These live outside `/api` and need no token:

- `POST /hooks/{pipeline id}`: Git host webhooks, verified with the pipeline's secret. See
  [Triggers](/docs/triggers#webhooks).
- `GET /badge/{pipeline name}.svg`: a status badge; add `?branch=main` for one branch.

## Prometheus metrics

`GET /api/metrics` (any role) serves:

| Metric | Meaning |
|---|---|
| `goose_agents_online` | Agents currently connected |
| `goose_agent_running_jobs{agent}` | Jobs running per agent |
| `goose_jobs_queued`, `goose_jobs_running` | Queue depth and running jobs |
| `goose_runs_24h_total`, `goose_runs_24h_failed` | Runs in the last 24 hours |
| `goose_runs_24h_success_ratio` | Share of successful runs in the last 24 hours |
| `goose_runs_24h_avg_duration_seconds` | Average run duration in the last 24 hours |

```yaml
# prometheus.yml
scrape_configs:
  - job_name: plumber
    metrics_path: /api/metrics
    authorization: { credentials: "<api token>" }
    static_configs: [{ targets: ["ci.example.com"] }]
    scheme: https
```
