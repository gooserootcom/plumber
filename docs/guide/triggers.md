---
title: Triggers & webhooks
section: pipelines
order: 20
summary: Start runs from pushes, pull requests, tags, other pipelines, the API or a button.
---

The `on:` block says what starts a run:

```yaml
on:
  push: { branches: [main, "release/*", "!wip/*"], paths: ["src/**"] }
  pull_request: { branches: [main] }
  tag: { branches: ["v*"] }          # tag name patterns
  pipeline: [{ name: build-lib, status: [success] }]
  manual: true                       # default true
```

Time-based triggers (`cron`, `poll`) are covered in [Schedules](/docs/schedules).

## Branch and path filters

`branches` and `paths` take glob patterns. `*` matches within one path segment, `**` crosses `/`,
and a leading `!` excludes. A push starts a run when its branch matches and at least one changed
file matches `paths` (no `paths` means any change). For `tag`, the patterns apply to the tag name.

Commits whose message contains `[skip ci]` or `[ci skip]` never start a run.

## Pull requests

`pull_request` runs when a pull request (GitLab: merge request) is opened, reopened or receives new
commits. `branches` filters on the **source** branch. Inside the run, `event` is `pull_request` and
the commit is the head of the pull request, so the result shows on the PR through
[commit status](/docs/commit-status).

## Webhooks

A pipeline's **Triggers & webhooks** tab shows its **Payload URL** (`<server>/hooks/<id>`) and
**Secret**. Add them to your Git host:

| Host | Where | Settings |
|---|---|---|
| GitHub / Gitea / Forgejo | Repo → Settings → Webhooks | Payload URL, content type `application/json`, **Secret** |
| GitLab | Project → Settings → Webhooks | URL, **Secret token** |
| Bitbucket | Repository settings → Webhooks | URL, **Secret** (or append `?token=<secret>`) |
| Anything else | `curl -X POST '<payload URL>?token=<secret>' -d '{"branch":"main"}'` | Generic trigger |

Signatures are verified for every provider. The generic webhook accepts JSON with `branch`, `tag`,
`commit`, `message`, `actor` and `files`, and the token as `?token=` or an `X-Goose-Token` header.
The Git host must be able to reach Plumber, so set `--url` to its public address. If it can't,
use [`poll`](/docs/schedules#polling-for-new-commits) instead.

## Upstream pipelines

```yaml
on:
  pipeline:
    - { name: build-lib }                        # after a successful run
    - { name: nightly-db, status: [failure] }    # success (default) | failure | any
```

The downstream run builds its own default branch and shows the upstream run as its actor.

## Manual runs and the API

The **Run pipeline** button asks for a branch and every [parameter](/docs/parameters).
`manual: false` hides the button and refuses manual and API runs.

The same thing over the API, with a token from **Profile → API tokens**:

```bash
curl -X POST https://ci.example.com/api/pipelines/42/run \
  -H "Authorization: Bearer $GOOSE_TOKEN" -H "Content-Type: application/json" \
  -d '{"branch":"main","params":{"target":"staging"}}'
```

The body accepts `branch`, `tag`, `commit` and `params`. Runs started this way show the trigger
`api`.

## Inside a run

`${{ trigger }}` is one of `push`, `tag`, `pull_request`, `cron`, `poll`, `upstream`, `manual`,
`api`, `webhook` or `rerun`. `${{ event }}` and `${{ actor }}` say what happened and who caused it.
Use them in [conditions](/docs/conditions), for example `if: event == 'pull_request'`.
