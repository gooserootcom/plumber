---
title: Conditions & expressions
section: pipelines
order: 60
summary: if conditions, ${{ }} expressions, the variables they can read and the built-in functions.
---

`${{ … }}` expressions work in almost every string value: `run`, `env`, `image`, `with`, cache keys,
approval messages. `if:` takes an expression without the braces.

```yaml
deploy:
  if: branch == 'main' && params.target != 'none'
  steps:
    - ./deploy.sh ${{ params.target }} ${{ commit.short }}
```

## Variables

| Variable | Meaning |
|---|---|
| `branch`, `tag`, `ref` | What is being built (`ref` is `refs/heads/…` or `refs/tags/…`) |
| `event`, `trigger`, `actor` | What started the run and who. See [Triggers](/docs/triggers). |
| `commit.sha`, `commit.short`, `commit.message` | The commit |
| `run.number`, `run.id`, `pipeline.name`, `pipeline.repo` | Run and pipeline identity |
| `params.NAME` | [Run parameters](/docs/parameters) |
| `matrix.KEY` | The current [matrix](/docs/matrix) combination |
| `needs.JOB.status`, `needs.JOB.outputs.KEY` | Results and outputs of dependencies |
| `secrets.NAME` | A [secret](/docs/secrets), masked in logs |
| `env.NAME` | Pipeline and job environment |
| `inputs.NAME` | Inputs, inside a custom plugin manifest |

## Operators

`==`, `!=`, `<`, `<=`, `>`, `>=`, `&&`, `||`, `!` and parentheses. Strings use single quotes.

## Functions

| Function | Use |
|---|---|
| `contains(a, b)` | Substring, or membership when `a` is a list |
| `startsWith(a, b)`, `endsWith(a, b)` | String prefix and suffix |
| `matches(value, 'release/*')` | Glob match (`**` crosses `/`) |
| `lower(s)`, `upper(s)` | Case |
| `format('{0}-{1}', a, b)` | String formatting |
| `default(a, b)` | `a`, or `b` when `a` is empty |
| `hashFiles('package-lock.json')` | Content hash, for cache keys |
| `success()`, `failure()`, `cancelled()`, `always()` | Status checks, see below |

## Status functions

Without a status function, a job runs only when every job it `needs` succeeded, and a step runs
only when every step before it succeeded. A status function in the condition replaces that rule:

| Condition | Runs when |
|---|---|
| *(none)* or `success()` | Everything before it succeeded |
| `failure()` | Something before it failed |
| `cancelled()` | The run was cancelled |
| `always()` | In every case: cleanup, notifications |

```yaml
report:
  needs: [test]
  if: always()
  steps: [./publish-report.sh]
```
