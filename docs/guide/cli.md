---
title: Command line
section: reference
order: 10
summary: Every goose subcommand and its flags.
---

```bash
goose server   [--addr :8080] [--data ./goose-data] [--url URL] [--builtin-capacity 4]
               [--builtin-labels a,b] [--log-level info]
goose agent    --server URL --token TOKEN [--name N] [--labels a,b] [--capacity 2] [--work DIR]
goose run      [goose.yml] [--job ID] [--param k=v]... [--branch NAME] [--keep]
goose validate [goose.yml]
goose import   Jenkinsfile > goose.yml
goose mcp      [--server URL] [--token TOKEN]
goose version
```

| Command | Purpose | Page |
|---|---|---|
| `server` | The server, web UI and built-in agent | [Deploying Plumber](/docs/deployment) |
| `agent` | A remote build agent | [Agents & labels](/docs/agents) |
| `run` | Run a pipeline locally, no server needed | [Run pipelines locally](/docs/local-runs) |
| `validate` | Check syntax and the job graph | [The goose.yml file](/docs/pipeline-file) |
| `import` | Convert a declarative Jenkinsfile | [Jenkins bridge](/docs/jenkins) |
| `mcp` | Stdio bridge to the server's MCP endpoint for AI assistants (`GOOSE_SERVER`, `GOOSE_TOKEN`) | [AI assistants (MCP)](/docs/mcp) |

Most flags also read an environment variable (`GOOSE_ADDR`, `GOOSE_DATA`, `GOOSE_URL`,
`GOOSE_SERVER`, `GOOSE_AGENT_TOKEN`…); see [Deploying Plumber](/docs/deployment#configuration).
