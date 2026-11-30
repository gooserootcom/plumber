# Plumber: how it works and how to use it

This guide explains what Plumber does, how to set it up, and walks through a complete example: a
pipeline that lints, tests in a matrix, packages an artifact and deploys behind an approval gate.
Every screenshot comes from a real run of that example ([`docs/example/demo-app`](example/demo-app)).

**Video walkthrough (2½ min):** [`docs/video/goose-walkthrough.mp4`](video/goose-walkthrough.mp4)
covers setup, creating the pipeline, running it, approving the deploy and reading the results.

- [1. How Plumber works](#1-how-plumber-works)
- [2. Install and start the server](#2-install-and-start-the-server)
- [3. Walkthrough: your first pipeline](#3-walkthrough-your-first-pipeline)
- [4. Writing goose.yml](#4-writing-gooseyml)
- [5. Other ways to create a pipeline](#5-other-ways-to-create-a-pipeline)
- [6. Triggers and webhooks](#6-triggers-and-webhooks)
- [7. Agents, secrets, plugins and settings](#7-agents-secrets-plugins-and-settings)
- [8. The command line](#8-the-command-line)
- [9. AI assistants (MCP)](#9-ai-assistants-mcp)
- [10. Troubleshooting](#10-troubleshooting)

---

## 1. How Plumber works

Plumber is a single Go binary (`goose`) that contains the server, the web UI, a build agent and a
CLI. You describe a pipeline in one YAML file, `goose.yml`. Plumber turns that file into a graph of
jobs and runs the jobs on agents.

```
           ┌─────────────── goose server ────────────────┐
 webhook ─▶│  API + UI ─▶ engine (triggers, planning,    │
 cron    ─▶│             scheduler, approvals)           │
 manual  ─▶│                    │            SQLite store │
           │                    ▼                         │
           │   built-in agent   ◀── job leases ──▶ remote agents (goose agent)
           └────────────────────┬────────────────────────┘
                                ▼
                 runner: checkout → steps (shell or Docker) → tests, artifacts, cache
```

What happens during a run:

1. **Trigger.** A run starts from a webhook push, a cron schedule, SCM polling, another pipeline
   finishing, the API, or the **Run pipeline** button.
2. **Plan.** The engine reads `goose.yml`, either stored inline in Plumber or fetched from the
   repository at the commit being built. It expands `matrix` jobs, evaluates `if:` conditions and
   builds the dependency graph from `needs`.
3. **Schedule.** Jobs whose dependencies are done are queued. Each job is leased to an agent whose
   labels match `runs_on`. The built-in agent runs 4 jobs in parallel by default. If an agent
   disappears, its lease expires and the job is requeued.
4. **Execute.** The agent checks out the repository into a fresh workspace and runs each step in a
   shell, or in a Docker container when the job sets `image:`. Logs stream live to the UI. Secrets
   are masked.
5. **Collect.** JUnit reports (`tests:`), files (`artifacts:`), caches and job outputs
   (`$GOOSE_OUTPUT`) are saved and made available to later jobs and in the UI.
6. **Gate and notify.** A job with `approval:` waits for an authorised user to approve or reject it.
   When the run finishes, notifications (Slack, webhook, email) and status badges update.

All state lives in the data directory (default `./goose-data`): `goose.db` (SQLite), `master.key`
(encrypts secrets), logs, artifacts and workspaces.

---

## 2. Install and start the server

### From source

Requires Go 1.26+ and Node 20+.

```bash
make all              # builds the UI into web/dist, then bin/goose with the UI embedded
./bin/goose server    # http://localhost:8080
```

### With Docker

```bash
docker build -t goosecicd/goose .
docker run -d -p 8080:8080 \
  -v goose-data:/data \
  -v /var/run/docker.sock:/var/run/docker.sock \
  goosecicd/goose
```

Mounting the Docker socket lets jobs that use `image:` start containers.

### Useful options

| Flag / env | Default | Purpose |
|---|---|---|
| `--addr` / `GOOSE_ADDR` | `:8080` | Listen address |
| `--data` / `GOOSE_DATA` | `./goose-data` | Data directory |
| `--url` / `GOOSE_URL` | | Public URL, used in webhook links, badges and notifications. Set this when Plumber sits behind a proxy or domain |
| `--builtin-capacity` | `4` | Parallel jobs on the built-in agent (`0` turns it off) |
| `GOOSE_ADMIN_USER` / `GOOSE_ADMIN_PASSWORD` | | Create the admin account on first start, with no setup screen |
| `GOOSE_MASTER_KEY` | | Secret encryption key. If unset, `master.key` is generated in the data directory. Back it up |

### First visit: create the admin account

Open the server in a browser. On a new server, the first screen creates the administrator account.
You can add more users later under **Settings → Users & roles**.

![Setup screen](images/01-setup.png)

After signing in you land on the dashboard, which is empty until you create a pipeline.

![Empty dashboard](images/02-dashboard-empty.png)

---

## 3. Walkthrough: your first pipeline

The example app is a tiny shell "calculator" with unit tests that write a JUnit report. Its
pipeline, [`docs/example/demo-app/goose.yml`](example/demo-app/goose.yml), has four jobs:

```
lint ──▶ test (matrix: fast, full) ──▶ build ──▶ deploy (approval gate)
```

```yaml
name: demo-app

on:
  manual: true
  push: { branches: [main] }

params:
  - name: environment
    type: choice
    options: [staging, production]
    default: staging
    description: Where the deploy job ships to

env:
  APP: demo-app

jobs:
  lint:
    steps:
      - name: Shell syntax check
        run: bash -n src/calc.sh tests/run.sh && echo "lint ok"

  test:
    needs: [lint]
    matrix:
      suite: [fast, full]          # two copies of this job, run in parallel
    env:
      SUITE: ${{ matrix.suite }}
    steps:
      - name: Unit tests
        run: bash tests/run.sh
    tests: [reports/*.xml]         # JUnit reports shown in the Tests tab

  build:
    needs: [test]
    steps:
      - name: Package
        run: |
          mkdir -p dist
          tar czf dist/$APP.tgz src
          echo "version=1.0.${{ run.number }}" >> $GOOSE_OUTPUT   # job output
    artifacts: [dist/**]           # kept and downloadable from the run

  deploy:
    needs: [build]
    approval:
      message: Ship this build?    # waits for a person to approve
    steps:
      - echo "Deploying $APP ${{ needs.build.outputs.version }} to ${{ params.environment }}"
```

### Step 1: put the example in a git repository

```bash
cp -R docs/example/demo-app ~/goose-demo/demo-app
cd ~/goose-demo/demo-app
git init -b main && git add . && git commit -m "Initial demo app"
```

In real use this is your GitHub, GitLab, Gitea or Bitbucket repository. Plumber accepts any URL that
`git` can clone, including a local path, which is what the walkthrough uses.

Optionally, try the pipeline on your machine before involving the server. `goose run` copies the
current directory into a temporary workspace and runs the jobs locally:

```bash
goose validate goose.yml          # ✔ goose.yml is valid: 4 job(s), order: lint → test → build → deploy
goose run goose.yml --job test    # runs just the test job (both matrix entries)
```

### Step 2: create the pipeline

Go to **New pipeline** (top right) and choose the **goose.yml in repository** tab. Fill in:

- **Name:** `demo-app`. Used in URLs and badges.
- **Folder:** `demos`. Optional grouping.
- **Repository URL:** the clone URL, here `~/goose-demo/demo-app` written as an absolute path.
- **Default branch:** `main`.
- **Credential:** leave as *None* for a public or local repository. For a private one, first add a
  secret holding a token or SSH key (see [Secrets](#secrets)).
- **Config path:** `goose.yml` (the default).

![Create a pipeline from goose.yml in the repository](images/03-new-pipeline.png)

Click **Create pipeline**. Because the configuration lives in the repository, each run reads
`goose.yml` from the commit being built, so changing the pipeline is just a commit and push.

### Step 3: check the configuration

The **Configuration** tab shows the job graph Plumber read from the repository. Here `test` is marked
`×2` because of its matrix, and `deploy` shows a lock because of its approval gate.

![Pipeline configuration and job graph](images/04-pipeline-config.png)

### Step 4: run it

Click **Run pipeline**. The run dialog lets you choose a branch, and it turns every `params:` entry
into a form field. Choose **production** for `environment` and click **Start run**.

![Run dialog with parameters](images/06-run-dialog.png)

The run page opens straight away. Jobs start as soon as their `needs` are done, so both `test` matrix
jobs run in parallel. Logs stream live, split by job and step.

![Run in progress](images/07-run-live.png)

### Step 5: approve the deploy

When `build` finishes, `deploy` stops at its approval gate. The run shows **Awaiting approval**, the
header shows a count of pending approvals, and a banner asks *Ship this build?*. Add an optional
comment, then **Approve** or **Reject**.

![Approval gate](images/08-approval.png)

Who may approve: by default any developer, maintainer or admin (viewers can't). To restrict it, list
usernames or roles in `approval.approvers`; admins can always approve. `approval.timeout` rejects the gate automatically after a set time.

### Step 6: read the results

After approval, `deploy` runs and the run finishes as **Success**: 5 of 5 jobs passed, and the log
shows who approved it.

![Successful run](images/09-run-success.png)

The deploy log shows the data flowing through the pipeline: `version` came from the `build` job's
`$GOOSE_OUTPUT`, and `production` came from the run parameter.

![Deploy log](images/10-deploy-log.png)

The other tabs on the run page:

| Tab | Shows |
|---|---|
| **Tests** | Every JUnit test case from all jobs, with pass, fail and skip filters |
| **Artifacts** | Files saved by `artifacts:`, with size and download link |
| **Parameters** | The values this run used |
| **Configuration** | The exact `goose.yml` this run executed |

![Tests tab](images/11-tests.png)
![Artifacts tab](images/12-artifacts.png)

Use **Re-run** to run the same commit and parameters again.

### Step 7: everyday views

**Pipelines** lists every pipeline by folder with its latest status. The dashboard summarises
success rate, activity, pending approvals and failing pipelines.

![Pipelines list](images/14-pipelines.png)
![Dashboard after the first run](images/15-dashboard.png)

---

## 4. Writing goose.yml

The full reference is built into the app under **Docs** (also see
[`examples/goose.yml`](../examples/goose.yml)). The essentials:

![In-app goose.yml reference](images/23-docs.png)

| Key | What it does |
|---|---|
| `on:` | Triggers: `push`, `pull_request`, `tag` (with `branches`/`paths` filters), `cron`, `poll`, `manual`, `pipeline` (upstream) |
| `params:` | Run parameters: `string`, `bool`, `choice` (or `select`), `text`, `secret`. Read them as `${{ params.name }}` |
| `env:` | Environment variables for every job (jobs and steps can add their own) |
| `defaults:` | `image`, `runs_on`, `timeout`, `retry`, `shell` for all jobs |
| `jobs.<id>.needs` | Dependencies. Jobs with no dependency between them run in parallel |
| `jobs.<id>.if` | Condition, e.g. `branch == 'main'`, `failure()`, `always()` |
| `jobs.<id>.matrix` | Fan out into one job per combination, read as `${{ matrix.key }}` |
| `jobs.<id>.image` / `services` | Run in Docker, with sidecar containers reachable by alias |
| `jobs.<id>.runs_on` | Agent labels this job needs |
| `jobs.<id>.approval` | Pause for a person: `message`, `approvers`, `timeout` |
| `jobs.<id>.tests` / `artifacts` / `cache` | JUnit globs, files to keep, cache `key` + `paths` |
| `jobs.<id>.retry` / `timeout` / `allow_failure` | Resilience |
| `steps[]` | A bare string is a shell command. Otherwise `run:` or `uses:` (plugin) with `with:`, `env:`, `if:`, `retry`, `timeout`, `continue_on_error` |
| `notify:` | Slack, Discord, Teams, webhook or email on `started`, `approval`, `success`, `failure`, `fixed`, `changed`, `cancelled` or `always` (default: failure, fixed). Server-wide rules live in **Settings → Notifications** |
| `commit_status:` | Report the run on the commit / pull request (on by default, see [section 6](#commit-status-on-pull-requests)) |
| `concurrency` / `cancel_previous` | Limit parallel runs, or cancel older runs on the same branch |

**Passing data between steps and jobs:**

- `echo "KEY=value" >> $GOOSE_ENV` exports a variable to later steps in the same job.
- `echo "key=value" >> $GOOSE_OUTPUT` sets a job output, read in later jobs as
  `${{ needs.<job>.outputs.key }}`.

**Variables available in every step:** `GOOSE_CI`, `GOOSE_PIPELINE`, `GOOSE_RUN_ID`,
`GOOSE_RUN_NUMBER`, `GOOSE_JOB`, `GOOSE_BRANCH`, `GOOSE_COMMIT`, `GOOSE_TAG`, `GOOSE_WORKSPACE`,
`GOOSE_SERVER_URL`, `GOOSE_AGENT`, `GOOSE_ATTEMPT`, `GOOSE_STEP`.

**Secrets:** `${{ secrets.NAME }}`, for example `env: { NPM_TOKEN: ${{ secrets.NPM_TOKEN }} }`.

---

## 5. Other ways to create a pipeline

**New pipeline** offers four starting points. You can change everything later.

| Tab | Use it when |
|---|---|
| **Design visually** | You want a no-code canvas: add job blocks, click to link dependencies, pick steps from a palette with forms. The **YAML** toggle shows the same pipeline as text, and both views stay in sync with live validation |
| **From a template** | You want a starter (Node.js, Go, Docker image, Jenkins plugins…) or one of the bundled [`examples/`](../examples). **Preview** shows the job graph, parameters and YAML first |
| **Import Jenkinsfile** | You are migrating from Jenkins. Paste a declarative Jenkinsfile and click **Convert**. Stages become jobs, `parallel` becomes sibling jobs, `when` becomes `if`, `input` becomes an approval, `post` becomes `always()`/`failure()` jobs. Non-shell steps run through the Jenkins bridge |
| **goose.yml in repository** | The pipeline should live with the code (the walkthrough above) |

With the first three, the pipeline is stored *inline* in Plumber and edited in the pipeline's
**Configuration** tab. A repository URL is still optional, for checkout.

![Visual designer](images/17-designer.png)
![Templates and examples](images/16-templates.png)
![Import a Jenkinsfile](images/18-import-jenkinsfile.png)

---

## 6. Triggers and webhooks

A pipeline's **Triggers & webhooks** tab lists the active triggers from `on:`, and shows the webhook
**Payload URL** and **Secret** plus a status badge URL.

![Triggers and webhooks](images/05-triggers.png)

To build on every push, add a webhook in your Git host:

| Host | Where | Settings |
|---|---|---|
| GitHub / Gitea | Repo → Settings → Webhooks | Payload URL, content type `application/json`, **Secret** = the secret shown |
| GitLab | Project → Settings → Webhooks | URL, **Secret token** = the secret shown |
| Bitbucket | Repository settings → Webhooks | URL, **Secret** = the secret shown (or append `?token=<secret>` to the URL) |
| Anything else | `curl -X POST <payload URL>?token=<secret>` or the `X-Goose-Token` header | Generic trigger |

Signatures are verified, the `on.push` branch and path filters apply, and a commit message containing
`[skip ci]` is ignored. The Git host must be able to reach Plumber, so set `--url` to the public
address. For hosts that can't reach the server, use `on: { poll: "5m" }` to check for new commits
on a schedule instead.

Status badge: `<server>/badge/<pipeline>.svg`.

### Commit status on pull requests

Plumber reports each run back to the Git host as a commit status. The commit and its pull request
show the result (pending while the run is queued, running or waiting for approval, then ✅ or ❌),
and the status links to the run. The check is named `plumber/<pipeline>`, so you can make it a
**required check** in branch protection (GitHub: Settings → Branches → *Require status checks*;
GitLab: Settings → Merge requests → *Pipelines must succeed*, which counts external statuses;
Bitbucket: branch restrictions → *Minimum successful builds*; Gitea/Forgejo: branch protection →
*Enable status check*).

It works with no configuration when all of these hold:

- the pipeline has a **repository URL** on GitHub, GitLab.com, Bitbucket Cloud, Codeberg or another
  host Plumber can recognise from its name (`gitlab.*`, `gitea.*`, `forgejo.*`, `*.ghe.com`);
- the pipeline's **git credential** is a token (not an SSH key) that can write commit statuses;
- the run knows its commit, which is true for push, tag, pull request and poll runs, and for
  manual runs of a `goose.yml` stored in the repository.

| Host | Token needs | API used |
|---|---|---|
| GitHub | Classic PAT with `repo:status` (or `repo`), or a fine-grained token with **Commit statuses: write** | `POST /repos/{owner}/{repo}/statuses/{sha}` |
| GitLab | Personal/project access token with `api` scope, Developer role | `POST /projects/{id}/statuses/{sha}` |
| Gitea / Forgejo | Token with `write:repository` | `POST /repos/{owner}/{repo}/statuses/{sha}` |
| Bitbucket Cloud | `user:app-password` or a repository access token with *Repositories: read & write* | `POST /repositories/{ws}/{repo}/commit/{sha}/statuses/build` |

Override the defaults, or turn reporting off, in `goose.yml`:

```yaml
commit_status:
  context: ci/backend                          # check name (default plumber/<pipeline>)
  token: ${{ secrets.STATUS_TOKEN }}           # default: the pipeline's git credential
  provider: gitlab                             # github | gitlab | gitea | bitbucket, for self-hosted hosts
  api_url: https://git.example.com/api/v4      # default: derived from the repository URL

# or
commit_status: false
```

For a self-hosted host with a name Plumber can't recognise, set `provider` (and `api_url` if the
API isn't at the usual path: `/api/v3` for GitHub Enterprise, `/api/v4` for GitLab, `/api/v1` for
Gitea). If a status can't be posted, the run is unaffected; the error goes to the server log and,
once per run, to the audit log as `commit_status.failed`. Set `--url` to Plumber's public address
so the status links work for reviewers.

---

## 7. Agents, secrets, plugins and settings

### Agents

The server includes a built-in agent. To add capacity or run on other machines or operating systems,
go to **Agents → Add agent** and copy the command it shows:

```bash
goose agent --server https://ci.example.com --token <registration token> \
  --name builder-1 --labels linux,docker --capacity 2
```

Agents connect outbound to the server, so they need no inbound port. A job runs on an agent that has
all of the labels in its `runs_on`. The registration token is exchanged for a per-agent token on
first connect.

![Agents](images/19-agents.png)

### Secrets

**Secrets** are encrypted at rest (AES-256-GCM) and masked in every log line, including
base64-encoded forms. Global secrets are available to every pipeline. A pipeline's own **Secrets** tab
holds secrets that only that pipeline can use and that override global ones. Use a secret as a
repository **Credential** to clone private repositories.

![Secrets](images/20-secrets.png)

#### External secret managers

A secret can also point at **HashiCorp Vault**, **AWS Secrets Manager** or **GCP Secret Manager**
instead of holding a value. Choose the **Source** when adding the secret and enter a reference.
Plumber stores only the reference, fetches the value when a job starts, and masks it like any
other secret. Pipelines don't change: it is still `${{ secrets.NAME }}`.

| Source | Reference | Credentials (server environment) |
|---|---|---|
| Vault | `secret/data/myapp#password` (API path without `/v1/`; KV v2 may omit `/data/`) | `VAULT_ADDR` + `VAULT_TOKEN`, or AppRole (`VAULT_ROLE_ID`, `VAULT_SECRET_ID[_FILE]`, `VAULT_APPROLE_MOUNT`), or Kubernetes auth (`VAULT_K8S_ROLE`, `VAULT_K8S_MOUNT`). Also `VAULT_NAMESPACE`, `VAULT_CACERT`, `VAULT_SKIP_VERIFY` |
| AWS | `prod/myapp/db#password` or a full ARN; `?version_stage=AWSPREVIOUS` / `?version_id=` before `#` | Standard chain: `AWS_ACCESS_KEY_ID`/`AWS_SECRET_ACCESS_KEY`, EKS web identity (IRSA), `~/.aws/credentials` (`AWS_PROFILE`), ECS task role, EC2 instance profile. Region from the ARN or `AWS_REGION` |
| GCP | `projects/p/secrets/db/versions/latest`, or `db[@version]` in `GOOGLE_CLOUD_PROJECT` | `GOOGLE_APPLICATION_CREDENTIALS` (service account key or gcloud user ADC), gcloud ADC, or the metadata server (GKE workload identity / GCE) |

`#key` selects one field when the stored value is a JSON object. Leave it off to get the whole
value (a single-key object is unwrapped automatically). Saving a reference checks that Plumber can
read it, unless you tick **Save without checking**. The Secrets page shows which providers are ready.

Values are cached for 5 minutes (`GOOSE_SECRETS_CACHE_TTL`, `0` disables caching). If the backend is
unreachable, the last good value is used for up to an hour. After that, jobs fail with an error naming the
secret, so a broken reference never quietly becomes an empty string. Over the API:
`POST /api/secrets {"name":"DB_PASSWORD","provider":"vault","ref":"secret/myapp#password"}`.

### Plugins

`uses:` steps call plugins:

- **Built-in:** `checkout`, `docker-build`, `junit`, `upload-artifact`, `slack`, `http`.
- **Custom:** a manifest wrapping a script, a container image or a Jenkins snippet.
- **Jenkins bridge:** Plumber runs (managed mode) or connects to (external mode) a Jenkins
  controller and runs `uses: jenkins/<step>` or `uses: jenkins` snippets on the job's workspace.
  Under **Plugins → Jenkins bridge** you can search and install plugins from the Jenkins update
  center.

![Plugins](images/21-plugins.png)

### Settings

Admins manage the server URL, run retention, email (SMTP), **Users & roles**
(viewer, developer, maintainer, admin) and the **Audit log**. Each user creates their own API
tokens under **Profile** (click your name at the bottom of the sidebar).

![Settings](images/22-settings.png)

---

## 8. The command line

```bash
goose server   [--addr :8080] [--data ./goose-data]       # the server and UI
goose agent    --server URL --token TOKEN [--name N] [--labels a,b] [--capacity 2]
goose run      [goose.yml] [--job ID] [--param k=v]       # run locally, no server needed
goose validate [goose.yml]                                # check syntax and the job graph
goose import   Jenkinsfile > goose.yml                    # convert a declarative Jenkinsfile
goose mcp      --server URL [--token TOKEN]               # MCP stdio bridge for AI assistants
goose version
```

`goose run` and `goose validate` are the fastest way to iterate on a pipeline before you push it.

---

## 9. AI assistants (MCP)

Plumber includes a [Model Context Protocol](https://modelcontextprotocol.io) server, so AI
assistants such as Claude Code, Claude Desktop, Cursor, VS Code Copilot and Goosebot chat bots
can operate it. They can list and run pipelines, wait for runs, explain failures from logs and test
results, approve gates, and write, validate and save `goose.yml`.

1. Create an API token under **Profile → API tokens**. For automation, create it as a dedicated
   user (for example `ai-bot`). The assistant gets that user's role: **viewer** to read and
   diagnose, **developer** to also run and approve, **maintainer** to also edit pipelines and
   secrets.
2. Connect the client:

   ```bash
   # Clients with HTTP support (Claude Code shown)
   claude mcp add --transport http plumber https://ci.example.com/mcp \
     --header "Authorization: Bearer $GOOSE_TOKEN"
   ```

   ```json
   // Clients that only start local commands (Claude Desktop shown): claude_desktop_config.json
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

3. Ask *"use Plumber's whoami tool"* to check the connection. Then try *"why did the last run of
   the backend pipeline fail?"*

All tool calls go through the same role checks and audit log as the REST API, and secret values are
never returned. The in-app **Docs** cover the setup for every client, the full tool list, reverse
proxy timeouts and troubleshooting. See *AI assistants (MCP)* and *Connecting AI assistants* under
Integrations ([`guide/mcp.md`](guide/mcp.md), [`guide/mcp-connect.md`](guide/mcp-connect.md)).

---

## 10. Troubleshooting

| Symptom | Check |
|---|---|
| Run fails at **Checkout** | The repository URL and branch are right, and the **Credential** secret holds a valid token or key for private repositories |
| "Could not load configuration" on a repo pipeline | `goose.yml` exists at the **Config path** on that branch. Run `goose validate` locally |
| Webhook doesn't start runs | The Git host can reach `--url`, the secret matches, the branch matches `on.push.branches`, and the commit message has no `[skip ci]` |
| Job stays **Queued** | An online agent has every label in `runs_on` and free capacity (see **Agents**) |
| `image:` jobs fail | The agent can reach Docker (mount `/var/run/docker.sock` when running Plumber in Docker) |
| Secrets unreadable after moving servers | Copy `master.key` along with `goose.db`, or set the same `GOOSE_MASTER_KEY` |
| Run fails with `secret X (vault:…)` | The server has credentials for that provider (Secrets page → External secret managers) and its policy/IAM role can read the path |

---

### Regenerating the screenshots and video

[`docs/video/record-walkthrough.js`](video/record-walkthrough.js) is the Playwright script that
produced every image here and the video. Start a fresh server, then run:

```bash
./bin/goose server --addr :8090 --data /tmp/goose-demo-data &
node record-walkthrough.js http://localhost:8090 docs/images /tmp/goose-video ~/goose-demo/demo-app
ffmpeg -i /tmp/goose-video/*.webm -c:v libx264 -crf 22 -pix_fmt yuv420p docs/video/goose-walkthrough.mp4
```

It needs `npm i playwright` and Google Chrome (it launches with `channel: 'chrome'`).
