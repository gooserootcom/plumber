---
title: Jobs and steps
section: pipelines
order: 40
summary: Dependencies, steps, plugins, retries, timeouts and failure handling.
---

## Jobs

Each key under `jobs` is a job id (letters, digits, `-`, `_`). A job runs on one agent in a fresh
workspace. Jobs with no `needs` between them run at the same time.

```yaml
defaults:
  image: node:22
  timeout: 30m

jobs:
  test:
    steps: [npm ci, npm test]
  build:
    needs: test                 # waits for test; also a list: [test, lint]
    steps: [npm run build]
```

| Key | Purpose |
|---|---|
| `name`, `stage` | Display name and an optional group label in the UI |
| `needs` | Jobs that must finish first. Cycles are rejected. |
| `if` | Run only when a [condition](/docs/conditions) holds |
| `image`, `services`, `shell`, `workdir` | How steps execute. See [Executors](/docs/executors). |
| `runs_on` | Agent labels. See [Agents](/docs/agents). |
| `env` | Variables for every step of this job |
| `matrix` | One copy per combination. See [Matrix builds](/docs/matrix). |
| `approval` | Wait for a person. See [Approval gates](/docs/approvals). |
| `tests`, `artifacts`, `cache` | See [Test reports](/docs/test-reports) and [Caching & artifacts](/docs/caching-artifacts) |
| `checkout: false` | Skip cloning the repository |
| `timeout` | Whole-job limit (default 60m, or `defaults.timeout`) |
| `retry` | Re-run the whole job on failure, on any agent |
| `allow_failure` | A failure doesn't fail the run |

## Steps

A bare string is a shell command. The long form adds options:

```yaml
steps:
  - npm ci
  - name: Unit tests
    run: npm test -- --reporter junit
    retry: 2                    # try up to 3 times, with a short back-off
    timeout: 10m
    env: { CI_SHARD: "1" }
    workdir: packages/api
  - name: Lint (non-blocking)
    run: npm run lint
    continue_on_error: true     # the job continues and can still succeed
  - uses: slack                 # a plugin
    with: { webhook: "${{ secrets.SLACK }}", message: "Tests passed" }
  - name: Always clean up
    if: always()
    run: ./cleanup.sh
```

Steps run in order and stop at the first failure, except steps whose `if:` uses a status function
(`always()`, `failure()`, …). To run several steps at the same time, put them in a
[parallel group](/docs/parallel-steps).

A multi-line `run:` is one script, executed with `bash -eo pipefail` (or `sh -e` when bash is
missing), so any failing command fails the step. `shell:` picks another interpreter: `sh`, `bash`,
`pwsh`, `python`.

`uses:` calls a [plugin](/docs/plugins); `with:` holds its inputs. Expressions work everywhere.

## Retry, timeout and failure: which to use

| You want | Use |
|---|---|
| A flaky command to try again | `retry:` on the step |
| A lost agent or broken machine to be survived | `retry:` on the job (requeued on any agent) |
| A step that may fail without failing the job | `continue_on_error: true` on the step |
| A job that may fail without failing the run | `allow_failure: true` on the job |
| A cleanup step after a failure | `if: always()` or `if: failure()` on the step |
