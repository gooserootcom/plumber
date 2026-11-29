---
title: Caching & artifacts
section: pipelines
order: 100
summary: Reuse dependency folders between runs, and keep build outputs for download.
---

## Cache

```yaml
jobs:
  test:
    cache:
      key: npm-${{ hashFiles('package-lock.json') }}
      paths: [node_modules, ~/.npm]
    steps: [npm ci, npm test]
```

- Before the steps, Plumber restores the cache saved under `key` for this pipeline, if any. The log
  says `✔ Cache hit` or `Cache miss`.
- After a **successful** job with a cache miss, it saves `paths` under `key`.
- Without `key`, the job's name is used.
- Build the key from the files that decide the contents (`hashFiles(...)`), so a changed lockfile
  starts a fresh cache.

Caches are stored per agent in its work directory and are scoped to one pipeline. A cache not
restored or saved for 14 days is deleted, and admins can set a size limit per agent or clear caches
by hand. See [Storage & cleanup](/docs/storage).

## Artifacts

```yaml
jobs:
  build:
    steps: [npm run build]
    artifacts: [dist/**, coverage/lcov.info]
```

Files matching the globs are uploaded when the job ends, **even when it fails**, so logs and
screenshots from a failing job are kept. They are listed on the run's **Artifacts** tab with size
and a download link. At most 500 files are uploaded per job; archive larger sets first.

To upload partway through a job, use the `upload-artifact` plugin:

```yaml
- uses: upload-artifact
  with: { path: "reports/*.html" }
```

Artifacts are removed together with their run when retention prunes old runs. They can also be
removed earlier by age or a total size limit, or by hand. See [Storage & cleanup](/docs/storage).
