---
title: Plugins
section: integrations
order: 10
summary: Built-in plugins for Docker, deploys, infrastructure and quality, plus your own manifest plugins.
---

A `uses:` step calls a plugin; `with:` holds its inputs. The **Plugins** page lists every plugin
with its inputs and an example, and the designer's step palette builds the form for you.

```yaml
- uses: docker-build
  with:
    image: ghcr.io/acme/web
    tags: "${{ commit.short }},latest"
    push: "true"
    registry: ghcr.io
    username: acme-bot
    password: ${{ secrets.GHCR_TOKEN }}
```

## Built-in plugins

| Plugin | What it does |
|---|---|
| `checkout` | Clone another repository or ref into the workspace (the pipeline repo is checked out automatically) |
| `docker-build` | Build, tag and optionally push an image with the host Docker; registry login included. Built images are removed from the agent after 7 days ([Storage](/docs/storage#docker-images)) |
| `junit` | Publish JUnit reports mid-job (see [Test reports](/docs/test-reports)) |
| `upload-artifact` | Upload files immediately (see [Caching & artifacts](/docs/caching-artifacts)) |
| `slack` | Post to a Slack incoming webhook |
| `http` | Call a URL, e.g. a deploy hook; fails on an unexpected status code |
| `ssh` | Upload files and run a script on one or more servers, with pinned host keys (built-in client) |
| `terraform` | `init` then `plan`, `apply`, `destroy`, `validate`, `fmt` or `output`. `plan` sets the output `has_changes` and uploads `tfplan.txt`; `apply` exposes Terraform outputs as job outputs |
| `ansible` | Run a playbook against an inventory file, a host list or inline INI |
| `sonarqube` | Scan and fail on the quality gate |
| `trivy` | Scan the filesystem or an image for CVEs, secrets and misconfiguration |

`terraform`, `ansible`, `sonarqube` and `trivy` use the binary on the agent when the job runs in
the shell and it's installed. Otherwise they run in the official image; override it with
`with: { image: … }`.

### Example: plan, approve, apply

```yaml
jobs:
  plan:
    steps:
      - uses: terraform
        with: { command: plan, dir: infra }
  apply:
    needs: plan
    if: needs.plan.outputs.has_changes == 'true'
    approval: { message: Apply the Terraform plan?, approvers: [maintainer] }
    steps:
      - uses: terraform
        with: { command: apply, dir: infra }
```

## Custom plugins

Maintainers can register a plugin under **Plugins → New plugin** (or `POST /api/plugins`) from a
small manifest. Inputs arrive as `INPUT_<NAME>` environment variables and as `${{ inputs.name }}`:

```yaml
name: semver-tag
description: Tag the repo with the next version
category: Release
inputs:
  bump: { description: "major | minor | patch", default: patch }
image: alpine/git:2.45          # optional: run in this image
run: |
  echo "bumping $INPUT_BUMP"
```

A manifest can wrap a Jenkins snippet instead of `run`:

```yaml
name: checkstyle
inputs:
  pattern: { default: "**/checkstyle-result.xml" }
jenkins: |
  recordIssues tools: [checkStyle(pattern: '${{ inputs.pattern }}')]
```

Names may contain lowercase letters, digits, `-`, `_` and `/`. Built-in names and `jenkins/…` are
reserved.

## Jenkins plugins

`uses: jenkins/<step>` and `uses: jenkins` run Jenkins Pipeline steps through the
[Jenkins bridge](/docs/jenkins).
