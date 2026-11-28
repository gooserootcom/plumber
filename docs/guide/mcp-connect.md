---
title: Connecting AI assistants
section: integrations
order: 51
summary: Step-by-step MCP setup for Claude Code, Claude Desktop, Cursor, VS Code, Windsurf, Codex and Goosebot, plus testing and troubleshooting.
---

This page connects an AI assistant to Plumber's [MCP server](/docs/mcp). It takes three steps:
create a token, choose how the client reaches the server, and add the client's configuration.

## Step 1: create an API token

The assistant acts as the token's owner, with that user's role. Decide what it may do first:

| The assistant should… | Give its user the role |
|---|---|
| Read pipelines, runs, logs and test results, and explain failures | **viewer** |
| Also start, re-run and cancel runs, and approve gates | **developer** |
| Also create and edit pipelines, manage secrets and quarantine tests | **maintainer** |

1. As an admin, create a user for the assistant (for example `ai-bot`) under
   **Settings → Users & roles**, with the role from the table. To let the assistant act as you,
   skip this step and use your own account.
2. Sign in as that user, open **Profile → API tokens**, type a name for the client (for example
   `claude-code-laptop`) and choose **Create**.
3. Copy the token (it starts with `gct_`). It is shown only once.

Use one token per client and machine, so you can revoke one without breaking the others.

## Step 2: choose how the client connects

| Transport | Use it when | What you configure |
|---|---|---|
| **HTTP** (recommended) | The client supports remote or "HTTP" MCP servers: Claude Code, Cursor, VS Code, Windsurf, Goosebot | URL `https://<server>/mcp` plus the header `Authorization: Bearer <token>` |
| **stdio bridge** | The client only starts local commands: Claude Desktop, Codex CLI and older clients | The command `goose mcp --server https://<server>`, with the token in `GOOSE_TOKEN` |

For the server address, use the URL people use to open the Plumber UI (**Settings → External URL**,
or `--url` / `GOOSE_URL`), such as `https://ci.example.com`. The MCP endpoint is that address followed
by `/mcp`.

### Getting `goose` for the stdio bridge

The bridge is the same `goose` binary that runs the server. Use any of these:

- **Build it:** `go build -o /usr/local/bin/goose ./cmd/goose` in a checkout of Plumber.
- **Docker:** use `docker` as the command, with these arguments:
  `run --rm -i -e GOOSE_TOKEN ntoric/plumber:latest mcp --server https://ci.example.com`.
  The `-i` flag is required, because the bridge talks over stdin.
- **On the Plumber host itself:** `docker exec -i -e GOOSE_TOKEN=gct_… plumber goose mcp --server http://127.0.0.1:8080`.

Desktop apps don't read your shell's `PATH`, so give the binary's **absolute path** (find it with
`which goose`).

## Step 3: configure your client

Replace `https://ci.example.com` with your server and `gct_…` with your token. Where the client
supports environment variables, keep the token in one rather than in a file you might commit.

### Claude Code

```bash
export GOOSE_TOKEN=gct_…
claude mcp add --transport http plumber https://ci.example.com/mcp \
  --header "Authorization: Bearer $GOOSE_TOKEN"
```

This registers the server for you on this machine. To share it with your team in a repository, add
`--scope project`, or commit this `.mcp.json` at the repository root. Each person sets their own
`GOOSE_TOKEN`:

```json
{
  "mcpServers": {
    "plumber": {
      "type": "http",
      "url": "https://ci.example.com/mcp",
      "headers": { "Authorization": "Bearer ${GOOSE_TOKEN}" }
    }
  }
}
```

Check it with `claude mcp list`, or run `/mcp` inside Claude Code.

### Claude Desktop

Open **Settings → Developer → Edit Config**, which opens `claude_desktop_config.json`
(`~/Library/Application Support/Claude/` on macOS, `%APPDATA%\Claude\` on Windows). Add:

```json
{
  "mcpServers": {
    "plumber": {
      "command": "/usr/local/bin/goose",
      "args": ["mcp", "--server", "https://ci.example.com"],
      "env": { "GOOSE_TOKEN": "gct_…" }
    }
  }
}
```

Quit and reopen Claude Desktop. **plumber** then appears under the tools (sliders) menu of the chat box.

Plumber authenticates with API tokens, not OAuth, so add it with the stdio bridge as shown above
rather than as a custom connector.

### Cursor

Open **Cursor Settings → MCP → Add new MCP server**, or edit `~/.cursor/mcp.json` (or
`.cursor/mcp.json` in a project):

```json
{
  "mcpServers": {
    "plumber": {
      "url": "https://ci.example.com/mcp",
      "headers": { "Authorization": "Bearer gct_…" }
    }
  }
}
```

### VS Code (GitHub Copilot agent mode)

Create `.vscode/mcp.json` in the workspace, or run **MCP: Add Server** from the command palette.
VS Code asks for the token the first time and stores it securely:

```json
{
  "servers": {
    "plumber": {
      "type": "http",
      "url": "https://ci.example.com/mcp",
      "headers": { "Authorization": "Bearer ${input:plumber-token}" }
    }
  },
  "inputs": [
    { "id": "plumber-token", "type": "promptString", "password": true, "description": "Plumber API token" }
  ]
}
```

Then choose **Start** above the server entry, and pick the Plumber tools in Copilot Chat's
**Agent** mode.

### Windsurf

Edit `~/.codeium/windsurf/mcp_config.json` (**Settings → Cascade → MCP servers → View raw config**):

```json
{
  "mcpServers": {
    "plumber": {
      "serverUrl": "https://ci.example.com/mcp",
      "headers": { "Authorization": "Bearer gct_…" }
    }
  }
}
```

### OpenAI Codex CLI

Add the server to `~/.codex/config.toml`:

```toml
[mcp_servers.plumber]
command = "goose"
args = ["mcp", "--server", "https://ci.example.com"]
env = { GOOSE_TOKEN = "gct_…" }
```

### Goosebot (Gooseroot Bots)

A Goosebot bot can use Plumber's tools in Slack, Telegram, WhatsApp or a web widget, so your team
can ask *"is main green?"* or *"deploy the API to staging"* in chat.

1. In Goosebot, open **Settings → MCP servers → Add MCP server**:

   | Field | Value |
   |---|---|
   | Name | `Plumber` |
   | Transport | Auto-detect (it connects with Streamable HTTP) |
   | Server URL | `https://ci.example.com/mcp` |
   | Authentication | **Bearer token**, with the Plumber token from step 1 in **Access token** |
   | Tool timeout (ms) | `60000`. The default of 30000 also works, because `wait_for_run` waits 25 seconds per call by default |

   Choose **Connect**. The server should show **Connected · plumber · Streamable HTTP**.
2. Open the bot's **Tools** tab, choose **MCP tools → Add MCP server → Plumber**, set the
   **Prefix** to `ci_`, and switch on only the tools the bot needs (see the table below).
   Then **Save**, and **Publish** to use it on channels.
3. To keep a team's bot on one pipeline, **pin** the `pipeline` input of its tools to that
   pipeline's name.

| Bot | Plumber token role | Tools to switch on |
|---|---|---|
| CI status ("why did it fail?") | viewer | `get_dashboard`, `list_pipelines`, `list_runs`, `get_run`, `diagnose_run`, `get_job_log`, `get_run_tests`, `wait_for_run` |
| Release helper | developer | The status tools above, plus `run_pipeline`, `rerun`, `cancel_run`, `approve_job` |

Goosebot's network guard refuses private addresses. If Plumber is only reachable inside your
network (`localhost`, `10.x`, `192.168.x`, or `host.docker.internal` when Goosebot runs in Docker),
set `ALLOW_PRIVATE_NETWORK_FETCH=true` on Goosebot's API and worker. Otherwise expose Plumber on a
public HTTPS URL.

Only give Plumber tools to bots that your own team uses, never to customer-facing bots. Every
person who can chat with the bot acts as the token's user, and pinning `pipeline` only steers the
model: it is not a permission boundary.

### Any other client

- **Streamable HTTP clients:** URL `https://<server>/mcp`, header `Authorization: Bearer <token>`.
- **stdio clients:** the command `goose`, the arguments `mcp --server https://<server>`, and the
  environment variable `GOOSE_TOKEN=<token>`. `--token` also works, but it shows up in process
  listings.
- **SSE-only clients** (the deprecated 2024 transport) can't reach `/mcp` directly. Use the stdio
  bridge instead.

## Step 4: check the connection

Ask the assistant *"Use Plumber's whoami tool"*. It should answer with the token's user and role.
After that, try:

- *"List the Plumber pipelines that are failing and explain why the latest run of each one failed."*
- *"Run the backend pipeline on branch `feature/login` and tell me when it finishes."*
- *"Write a goose.yml that lints and tests this repo, validate it, and create a pipeline called `web`."*

### Testing without an assistant

`curl` shows whether the server, the token and any proxy in between all work:

```bash
curl -s https://ci.example.com/mcp \
  -H "Authorization: Bearer $GOOSE_TOKEN" -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"whoami","arguments":{}}}'
```

To browse every tool interactively, run the MCP Inspector (`npx @modelcontextprotocol/inspector`)
and connect to `https://ci.example.com/mcp` with the transport **Streamable HTTP** and the header
`Authorization: Bearer <token>`.

## Behind a reverse proxy

`/mcp` is an ordinary JSON request and response, so no streaming settings are needed. Two things
matter:

- Pass the `Authorization` header through unchanged.
- `wait_for_run` can hold a request open for up to 5 minutes. Set the proxy's read timeout to at
  least 310 seconds, for example `proxy_read_timeout 310s;` in nginx. Otherwise the assistant sees
  a 504 error and has to call it again.

## Troubleshooting

| Symptom | Fix |
|---|---|
| `401 Unauthorized` / "an API token is required" | The token is missing, mistyped, deleted, or its user is disabled. The header must read `Authorization: Bearer gct_…`. Browser session cookies are not accepted |
| A tool says it "requires the developer role" | The token's user has a lower role. Raise it under **Settings → Users & roles**, or use another token |
| The assistant sees fewer tools than expected | The tool list is filtered by role. Check with the `whoami` tool |
| `405 Method Not Allowed` | The client is using the old SSE transport or a `GET` stream. Choose Streamable HTTP, or use the stdio bridge |
| Claude Desktop shows "Server disconnected" | The `command` path is wrong, or isn't absolute. Read the log at `~/Library/Logs/Claude/mcp-server-plumber.log`. The bridge prints its errors there |
| `wait_for_run` fails with 502 or 504 | A proxy timed out. See [Behind a reverse proxy](#behind-a-reverse-proxy) |
| Goosebot says "refusing to connect to private address" | Plumber has a private IP. Set `ALLOW_PRIVATE_NETWORK_FETCH=true` on Goosebot, or use a public URL |
| A Goosebot tool call times out | Raise the server's **Tool timeout (ms)** in Goosebot, or ask the bot to wait in shorter steps |
| Run links point to `localhost:8080` | Set the server's external URL (**Settings → External URL**, or `--url` / `GOOSE_URL`) |
| Approving a gate fails | The gate lists specific `approvers` and the token's user isn't one of them. See [Approvals](/docs/approvals) |

To cut an assistant off, **Revoke** its token under **Profile → API tokens**, or disable its user.
Every action it took is recorded in **Settings → Audit log** under its user.
