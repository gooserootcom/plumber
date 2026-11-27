---
title: Passing data
section: pipelines
order: 80
summary: Environment variables, exporting values between steps, and job outputs.
---

## Environment variables

`env` can be set at three levels; the most specific wins:

```yaml
env: { NODE_ENV: test }               # every job
jobs:
  test:
    env: { DATABASE_URL: postgres://db/test }   # every step of this job
    steps:
      - run: npm test
        env: { DEBUG: "1" }           # this step only
```

Values can use expressions, for example `NPM_TOKEN: ${{ secrets.NPM_TOKEN }}`.

## Between steps of a job: $GOOSE_ENV

Append `KEY=value` lines to the file named by `$GOOSE_ENV`. Later steps of the same job see them as
environment variables:

```yaml
steps:
  - echo "BUILD_ID=$(date +%s)" >> $GOOSE_ENV
  - echo "Building $BUILD_ID"
```

## Between jobs: $GOOSE_OUTPUT

Append `key=value` to `$GOOSE_OUTPUT` to publish a job output. Jobs that `need` it read
`${{ needs.<job>.outputs.<key> }}`:

```yaml
jobs:
  build:
    steps:
      - echo "version=1.4.${{ run.number }}" >> $GOOSE_OUTPUT
  deploy:
    needs: build
    steps:
      - ./deploy.sh ${{ needs.build.outputs.version }}
```

For multi-line values, both files accept the heredoc form used by GitHub Actions:

```bash
{
  echo "changelog<<EOF"
  git log --oneline -5
  echo "EOF"
} >> $GOOSE_OUTPUT
```

## Files between jobs

Jobs don't share a workspace. To hand over files, save them as [artifacts](/docs/caching-artifacts)
in one job and fetch them in the next, or build and use them in the same job.

## Variables in every step

See [Environment variables](/docs/environment) for the full list (`GOOSE_BRANCH`, `GOOSE_COMMIT`,
`GOOSE_RUN_NUMBER`, Jenkins-compatible aliases and more).
