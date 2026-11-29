---
title: Variables
section: integrations
order: 31
summary: Plain configuration values shared across pipelines, global or pipeline-scoped, read as ${{ vars.NAME }}.
---

```yaml
env:
  AWS_REGION: ${{ vars.AWS_REGION }}
jobs:
  deploy:
    if: vars.DEPLOY_ENABLED == 'true'
    steps:
      - ./deploy.sh --host ${{ vars.DEPLOY_HOST }}
```

Variables hold non-sensitive settings that you want to change without editing `goose.yml`:
regions, hostnames, version numbers, feature flags. For tokens, passwords and keys use
[secrets](/docs/secrets).

## Global and pipeline variables

The **Variables** page (maintainer role) holds **global** variables, available to every pipeline. A
pipeline's own **Variables** tab holds variables only that pipeline sees. A pipeline variable
overrides a global variable with the same name, so you can set a default globally and change it for
one pipeline.

Names look like environment variables (letters, digits and underscores). Values are plain text, up
to 64 KiB each, and may span several lines.

## Using variables

`${{ vars.NAME }}` works anywhere expressions do: `run:` scripts, `env:` at any level, plugin
`with:` inputs, step and job `if:` conditions, notification targets and `commit_status.token`. A
variable that isn't defined expands to an empty string.

Variables aren't exported as environment variables automatically. Map the ones a script needs:

```yaml
env:
  DEPLOY_HOST: ${{ vars.DEPLOY_HOST }}
```

Values are read when each job starts, so a change applies to jobs that start after you save it,
including later jobs of a run already in progress.

## Variables vs. secrets

| | Variables | Secrets |
|---|---|---|
| Expression | `${{ vars.NAME }}` | `${{ secrets.NAME }}` |
| Storage | Plain text | Encrypted (AES-256-GCM) or an external manager |
| Shown in the UI and API | Yes | Never after saving |
| Masked in logs | No | Yes |

## Over the API

```bash
curl -X POST https://ci.example.com/api/variables -H "Authorization: Bearer $GOOSE_TOKEN" \
  -d '{"name":"DEPLOY_HOST","value":"app.internal","pipeline_id":0}'
```

`GET /api/variables?pipeline_id=N` lists one scope (`0` = global; omit it to list all), and
`DELETE /api/variables/{id}` removes one.

## Local runs

`goose run` reads variables from `GOOSE_VAR_<NAME>` environment variables. See
[Run pipelines locally](/docs/local-runs).
