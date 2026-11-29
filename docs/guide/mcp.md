---
title: AI assistants (MCP)
section: integrations
order: 50
summary: Let Claude, Cursor, VS Code and other AI agents run, diagnose and edit pipelines over the Model Context Protocol.
---

Plumber has a built-in [Model Context Protocol](https://modelcontextprotocol.io) server. With it,
an AI assistant can start runs, wait for them, explain failures from the logs, approve gates, and
write, validate and save `goose.yml`. Ask it things like *"why did the last deploy fail?"* or *"add a
lint job to the backend pipeline and run it"*.

## Connect a client

1. Create an [API token](/docs/users-roles#api-tokens) under **Profile → API tokens**. The assistant
   acts as the token's owner, with that user's role.
2. Add Plumber to your client. Clients with HTTP support use `https://<your server>/mcp` with the
   header `Authorization: Bearer <token>`. Clients that only start local commands run
   `goose mcp --server https://<your server>` with `GOOSE_TOKEN` set.

For example, in Claude Code:

```bash
claude mcp add --transport http plumber https://ci.example.com/mcp \
  --header "Authorization: Bearer $GOOSE_TOKEN"
```

[Connecting AI assistants](/docs/mcp-connect) has step-by-step setup for Claude Code, Claude
Desktop, Cursor, VS Code, Windsurf, Codex and Goosebot, plus how to test the connection, proxy
settings and troubleshooting.

## Tools

The assistant only sees the tools its role may use. Pipelines can be named by id or by name.

| Tool | What it does | Role |
|---|---|---|
| `whoami`, `get_dashboard` | Current user; overview of active, failing and waiting runs, queue and agents | viewer |
| `list_pipelines`, `get_pipeline` | Pipelines, health and last run; one pipeline's goose.yml, params, job graph and schedules | viewer |
| `list_runs`, `get_run` | Recent runs by pipeline, status and branch; one run's jobs, steps, outputs and artifacts | viewer |
| `diagnose_run` | The failed jobs of a run with their failed step, error, log tail and failed tests | viewer |
| `get_job_log` | The end of a job's log, or only the lines matching some text | viewer |
| `wait_for_run` | Wait until a run finishes or reaches an approval gate (up to 5 minutes per call) | viewer |
| `get_run_tests`, `get_test_health` | Test results of a run; flaky and quarantined tests of a pipeline | viewer |
| `validate_pipeline`, `import_jenkinsfile` | Check a goose.yml; convert a declarative Jenkinsfile | viewer |
| `list_agents`, `list_plugins`, `read_docs` | Agents, step plugins and this guide | viewer |
| `run_pipeline`, `rerun`, `cancel_run` | Start, repeat or stop runs | developer |
| `approve_job` | Approve or reject a waiting gate | developer |
| `create_pipeline`, `update_pipeline`, `delete_pipeline` | Manage pipelines (`delete_pipeline` must be given the exact name to confirm) | maintainer |
| `list_secrets`, `set_secret` | Secret names (never values); create or replace a secret | maintainer |
| `list_variables`, `set_variable`, `delete_variable` | Plain variables with their values; create, replace or delete one | maintainer |
| `quarantine_test`, `release_test` | Manage flaky test quarantine | maintainer |

This guide is also exposed as MCP resources (`plumber://docs/<page>`), so the assistant can look up
goose.yml syntax before writing a pipeline.

## Safety

- Every tool goes through the same checks as the [REST API](/docs/api): roles, approver lists,
  validation and the audit log. Runs started by an assistant show the trigger `api` and the token
  owner as the actor.
- Secret values are never returned, and job logs are masked as usual.
- Most clients ask you before calling a tool that changes something. Tools are annotated as
  read-only or destructive so the client can tell them apart.
- Revoke the token, or disable its user, to cut the assistant off immediately.

## Protocol details

`POST /mcp` speaks JSON-RPC 2.0 over the stateless form of MCP's Streamable HTTP transport (protocol
revisions 2024-11-05 to 2025-11-25). Replies are plain JSON, there are no sessions, and `GET /mcp`
returns 405. Only bearer tokens are accepted, not UI session cookies.
