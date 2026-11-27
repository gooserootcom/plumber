---
title: Commit status on pull requests
section: integrations
order: 40
summary: Show ✅/❌ for each run on the commit and pull request, and make Plumber a required check.
---

Plumber reports every run back to the Git host as a commit status. The commit and its pull request
show the result (pending while the run is queued, running or waiting for approval, then ✅ or ❌),
and the status links to the run.

The check is named `plumber/<pipeline>`, so you can make it a **required check**:

| Host | Where |
|---|---|
| GitHub | Settings → Branches → *Require status checks to pass* |
| GitLab | Settings → Merge requests → *Pipelines must succeed* (counts external statuses) |
| Bitbucket | Branch restrictions → *Minimum successful builds* |
| Gitea / Forgejo | Branch protection → *Enable status check* |

## When it works without configuration

- The pipeline has a **repository URL** on GitHub, GitLab.com, Bitbucket Cloud, Codeberg, or a host
  Plumber recognises from its name (`gitlab.*`, `gitea.*`, `forgejo.*`, `*.ghe.com`).
- The pipeline's **git credential** is a token (not an SSH key) that can write commit statuses.
- The run knows its commit. That's true for push, tag, pull request and poll runs, and for manual
  runs of a `goose.yml` stored in the repository.

| Host | Token needs |
|---|---|
| GitHub | Classic PAT with `repo:status` (or `repo`), or a fine-grained token with **Commit statuses: write** |
| GitLab | Personal or project access token with `api` scope, Developer role |
| Gitea / Forgejo | Token with `write:repository` |
| Bitbucket Cloud | `user:app-password`, or a repository access token with *Repositories: read & write* |

## Configuration

```yaml
commit_status:
  context: ci/backend                       # check name (default plumber/<pipeline>)
  token: ${{ secrets.STATUS_TOKEN }}        # default: the pipeline's git credential
  provider: gitlab                          # github | gitlab | gitea | bitbucket (self-hosted hosts)
  api_url: https://git.example.com/api/v4   # default: derived from the repository URL

# or turn it off
commit_status: false
```

For a self-hosted host with a name Plumber can't recognise, set `provider`, and `api_url` if the API
isn't at the usual path (`/api/v3` for GitHub Enterprise, `/api/v4` for GitLab, `/api/v1` for
Gitea).

## When posting fails

The run is never affected. The error goes to the server log and, once per run, to the audit log as
`commit_status.failed`. Set `--url` to Plumber's public address so the status links work for
reviewers.
