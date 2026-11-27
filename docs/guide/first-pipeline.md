---
title: Your first pipeline
section: start
order: 30
summary: Lint, test in a matrix, package an artifact and deploy behind an approval gate.
---

This walkthrough uses the **demo-app** example that ships with Plumber (it is listed under
[Examples](/docs/examples)). Its pipeline has four jobs:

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
      - bash tests/run.sh
    tests: [reports/*.xml]         # JUnit reports shown in the Tests tab

  build:
    needs: [test]
    steps:
      - run: |
          mkdir -p dist
          tar czf dist/$APP.tgz src
          echo "version=1.0.${{ run.number }}" >> $GOOSE_OUTPUT
    artifacts: [dist/**]

  deploy:
    needs: [build]
    approval:
      message: Ship this build?
    steps:
      - echo "Deploying $APP ${{ needs.build.outputs.version }} to ${{ params.environment }}"
```

## 1. Create the pipeline

Go to **New pipeline**. Pick one of:

- **goose.yml in repository**: enter the repository URL, branch and config path. Each run reads
  `goose.yml` from the commit being built, so changing the pipeline is a commit and push.
- **From a template → Examples → demo-app → Use**: stores the pipeline inline in Plumber.

For a private repository, first add a secret holding a token or SSH key and choose it as the
**Credential** (see [Secrets](/docs/secrets)).

## 2. Check the configuration

The pipeline's **Configuration** tab shows the job graph. `test` is marked `×2` because of its
matrix and `deploy` shows a lock because of its approval gate.

## 3. Run it

Click **Run pipeline**. Every `params:` entry becomes a form field. Choose **production** and start
the run. Jobs start as soon as their `needs` are done, so both `test` jobs run at the same time.
Logs stream live, split by job and step.

## 4. Approve the deploy

When `build` finishes, `deploy` waits at its gate. The run shows **Awaiting approval** and a banner
asks *Ship this build?*. Approve or reject it, with an optional comment. Who may approve is covered
in [Approval gates](/docs/approvals).

## 5. Read the results

| Tab | Shows |
|---|---|
| **Jobs** | Each job's log, split into collapsible steps |
| **Tests** | Every JUnit test case, with pass, fail and skip filters |
| **Artifacts** | Files saved by `artifacts:`, with download links |
| **Parameters** | The values this run used |
| **Configuration** | The exact `goose.yml` this run executed |

The deploy log shows data flowing through the pipeline: `version` came from the `build` job's
`$GOOSE_OUTPUT`, and `production` from the run parameter. **Re-run** repeats the same commit,
parameters and configuration.

## Next steps

- Build on every push: [Triggers & webhooks](/docs/triggers).
- Show ✅/❌ on pull requests: [Commit status](/docs/commit-status).
- Speed up a job by running its checks side by side: [Parallel steps](/docs/parallel-steps).
