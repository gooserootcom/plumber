---
title: Run pipelines locally
section: running
order: 30
summary: Validate and run goose.yml on your machine before pushing, with no server.
---

The `goose` binary runs pipelines locally with the same engine the server uses.

```bash
goose validate                        # checks ./goose.yml
goose run                             # runs every job
goose run --job test                  # one job (its needs are ignored)
goose run --param target=staging      # repeatable
goose run --branch main               # what ${{ branch }} reports (default "local")
goose run ci/goose.yml --keep         # another file; keep the temporary data directory
```

`goose run` copies the current directory into a temporary workspace, so your working copy is never
modified. Jobs with `image:` need Docker on your machine. Logs print to the terminal, and the exit
code is non-zero when the run fails.

Good uses:

- Iterating on a new step without pushing commits.
- Reproducing a failure seen in CI with the same parameters.
- Checking a pipeline change in a pre-commit hook with `goose validate`.

## Secrets

Server secrets aren't available locally. Provide them as environment variables named
`GOOSE_SECRET_<NAME>`; the pipeline reads them as `${{ secrets.NAME }}` and they are masked in the
output like on the server:

```bash
GOOSE_SECRET_NPM_TOKEN=... goose run --job publish
```

Server [variables](/docs/variables) work the same way: set `GOOSE_VAR_<NAME>` and the pipeline reads
it as `${{ vars.NAME }}` (not masked):

```bash
GOOSE_VAR_DEPLOY_HOST=staging.internal goose run --job deploy
```

## Differences from the server

- There are no webhooks or schedules; every local run is a manual run on `--branch`.
- Approval gates can't be answered from the terminal: a job with `approval:` waits until you press
  Ctrl-C. Use `--job` to run the jobs before or after the gate on their own.
- All CPU cores are used as capacity, so independent jobs run in parallel.
