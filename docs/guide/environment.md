---
title: Environment variables
section: reference
order: 20
summary: Variables Plumber sets in every step, including Jenkins-compatible aliases.
---

| Variable | Value |
|---|---|
| `CI`, `GOOSE`, `GOOSE_CI` | `true` |
| `GOOSE_PIPELINE` | Pipeline name |
| `GOOSE_RUN_ID`, `GOOSE_RUN_NUMBER` | Run id and per-pipeline number |
| `GOOSE_JOB`, `GOOSE_JOB_ID` | Job key (e.g. `test (node=20)`) and its id |
| `GOOSE_STEP` | Step position, starting at 1 |
| `GOOSE_ATTEMPT` | Job attempt, starting at 1 |
| `GOOSE_BRANCH`, `GOOSE_TAG`, `GOOSE_COMMIT` | What is being built |
| `GOOSE_WORKSPACE` | The job's workspace directory |
| `GOOSE_AGENT` | Agent name |
| `GOOSE_SERVER_URL` | Plumber's public URL |
| `GOOSE_OUTPUT` | File for job outputs. See [Passing data](/docs/data-flow) |
| `GOOSE_ENV` | File for variables exported to later steps |
| `MATRIX_<KEY>` | Matrix values, upper-cased key |
| `PARAM_<NAME>` | Run parameters, upper-cased name |
| `INPUT_<NAME>` | Plugin inputs, inside custom plugins |

## Jenkins-compatible aliases

To ease migration, these Jenkins names are set too:

| Jenkins | Same as |
|---|---|
| `BUILD_NUMBER` | `GOOSE_RUN_NUMBER` |
| `JOB_NAME` | `GOOSE_PIPELINE` |
| `WORKSPACE` | `GOOSE_WORKSPACE` |
| `BRANCH_NAME` | `GOOSE_BRANCH` |
| `GIT_COMMIT` | `GOOSE_COMMIT` |

Your own variables from `env:` (pipeline, job and step) are added on top. See
[Passing data](/docs/data-flow).
