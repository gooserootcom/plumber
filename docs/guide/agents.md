---
title: Agents & labels
section: running
order: 20
summary: Add build machines, route jobs with labels and understand leases.
---

## The built-in agent

The server runs jobs itself with a built-in agent: 4 jobs at a time by default.

| Flag | Effect |
|---|---|
| `--builtin-capacity 8` | Run up to 8 jobs at once (`0` turns the built-in agent off) |
| `--builtin-labels gpu,large` | Extra labels (env `GOOSE_BUILTIN_LABELS`) |

## Remote agents

To add capacity, or to build on other operating systems, go to **Agents → Add agent** and run the
command it shows on the new machine:

```bash
goose agent --server https://ci.example.com --token <registration token> \
  --name builder-1 --labels linux,docker --capacity 2 --work /var/lib/goose-agent
```

Agents connect **outbound** to the server over HTTPS (long polling), so they need no open inbound
port and work behind NAT. The registration token is exchanged for a per-agent token on first
connect. Admins can rotate the registration token on the Agents page.

| Flag | Env | Default |
|---|---|---|
| `--server` | `GOOSE_SERVER` | |
| `--token` | `GOOSE_AGENT_TOKEN` | |
| `--name` | `GOOSE_AGENT_NAME` | host name |
| `--labels` | `GOOSE_AGENT_LABELS` | |
| `--capacity` | | `2` |
| `--work` | `GOOSE_AGENT_WORK` | `./goose-agent` |

## Labels and runs_on

Every agent has automatic labels: its OS (`linux`, `darwin`, `windows`), its architecture (`amd64`,
`arm64`), `docker` when Docker is available, and `builtin` for the server's own agent. A job runs
on an agent that has **all** of its `runs_on` labels:

```yaml
defaults:
  runs_on: [linux]
jobs:
  ios:
    runs_on: [darwin, arm64]
    steps: [xcodebuild test]
```

A job with no matching online agent stays **queued** and the run page says why.

## Leases and failures

An agent leases a job and sends a heartbeat every few seconds. If heartbeats stop for 90 seconds
(machine lost, network down), the lease expires: the job is requeued when it has a job-level
`retry` attempt left, otherwise it fails with *lost contact with agent*. When the server restarts,
jobs running on the built-in agent are handled the same way, while remote agents keep running and
report back.

## Workspaces

Each job gets a fresh directory under the agent's work directory, deleted when the job ends.
[Caches](/docs/caching-artifacts) live in the same work directory, per pipeline. Agents clean
unused caches, leftover workspaces and old Docker images every hour, using the policy set on the
server. See [Storage & cleanup](/docs/storage).
