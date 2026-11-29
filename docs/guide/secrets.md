---
title: Secrets
section: integrations
order: 30
summary: Encrypted secrets, pipeline scoping, git credentials and external managers (Vault, AWS, GCP).
---

```yaml
env:
  NPM_TOKEN: ${{ secrets.NPM_TOKEN }}
steps:
  - uses: slack
    with: { webhook: "${{ secrets.SLACK_WEBHOOK }}", message: Deployed }
```

## Storing secrets

The **Secrets** page (maintainer role) holds **global** secrets, available to every pipeline. A
pipeline's own **Secrets** tab holds secrets only that pipeline can use; they override global
secrets with the same name.

- Values are encrypted at rest with AES-256-GCM using the server's master key (`master.key` in the
  data directory, or `GOOSE_MASTER_KEY`). Back it up: without it, secrets can't be decrypted.
- Values are masked in every log line, including base64-encoded forms and each line of multi-line
  values.
- Secret values are never shown again after saving; the API returns names only.

## Git credentials

Choose a secret as a pipeline's **Credential** to clone private repositories:

| Secret holds | Used as |
|---|---|
| A token (`ghp_…`, a GitLab PAT…) | HTTPS username `x-access-token`, password the token |
| `user:password` or `user:app-password` | HTTPS basic auth |
| An SSH private key (`-----BEGIN … PRIVATE KEY-----`) | SSH key for `git@…` URLs |

The same token reports [commit statuses](/docs/commit-status) unless you configure another.

## External secret managers

A secret can point at **HashiCorp Vault**, **AWS Secrets Manager** or **GCP Secret Manager** instead
of holding a value. Choose the **Source** when adding it and enter a reference. Plumber stores only
the reference, fetches the value when a job starts, and masks it like any other secret. Pipelines
don't change: it's still `${{ secrets.NAME }}`.

| Source | Reference | Credentials (server environment) |
|---|---|---|
| Vault | `secret/data/myapp#password` (API path without `/v1/`; KV v2 may omit `/data/`) | `VAULT_ADDR` + `VAULT_TOKEN`, or AppRole (`VAULT_ROLE_ID`, `VAULT_SECRET_ID[_FILE]`, `VAULT_APPROLE_MOUNT`), or Kubernetes auth (`VAULT_K8S_ROLE`, `VAULT_K8S_MOUNT`). Also `VAULT_NAMESPACE`, `VAULT_CACERT`, `VAULT_SKIP_VERIFY` |
| AWS | `prod/myapp/db#password` or a full ARN; `?version_stage=AWSPREVIOUS` or `?version_id=` before `#` | The standard chain: access keys, EKS web identity (IRSA), `~/.aws/credentials` (`AWS_PROFILE`), ECS task role, EC2 instance profile. Region from the ARN or `AWS_REGION` |
| GCP | `projects/p/secrets/db/versions/latest`, or `db[@version]` in `GOOGLE_CLOUD_PROJECT` | `GOOGLE_APPLICATION_CREDENTIALS`, gcloud ADC, or the metadata server (GKE workload identity, GCE) |

`#key` selects one field when the stored value is a JSON object. Without it you get the whole value
(a single-key object is unwrapped). Saving a reference checks that Plumber can read it, unless you
tick **Save without checking**. The Secrets page shows which providers are ready.

Values are cached for 5 minutes (`GOOSE_SECRETS_CACHE_TTL`, `0` disables caching). If the backend
is unreachable, the last good value is used for up to an hour. After that, jobs fail with an error
naming the secret, so a broken reference never quietly becomes an empty string.

Over the API:

```bash
curl -X POST https://ci.example.com/api/secrets -H "Authorization: Bearer $GOOSE_TOKEN" \
  -d '{"name":"DB_PASSWORD","provider":"vault","ref":"secret/myapp#password"}'
```

For non-sensitive settings (regions, hostnames, flags) use [variables](/docs/variables) instead:
they're visible in the UI and not masked.

## Local runs

`goose run` reads secrets from `GOOSE_SECRET_<NAME>` environment variables. See
[Run pipelines locally](/docs/local-runs).
