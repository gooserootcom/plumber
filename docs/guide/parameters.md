---
title: Run parameters
section: pipelines
order: 70
summary: Ask for inputs when a run starts, like Jenkins "build with parameters".
---

```yaml
params:
  - { name: target, type: choice, options: [staging, production], description: Where to deploy }
  - { name: dry_run, type: bool, default: "true" }
  - { name: version, type: string, required: true }
  - { name: notes, type: text }
  - { name: api_key, type: secret }
```

The **Run pipeline** dialog shows each parameter as a form field. Read values as
`${{ params.target }}`, or `$PARAM_TARGET` inside steps.

| Type | Field | Value |
|---|---|---|
| `string` (default) | Text input | As typed |
| `text` | Multi-line text area | As typed |
| `bool` | Switch | `"true"` or `"false"` |
| `choice` (or `select`) | Drop-down of `options` | One option (default: the first) |
| `secret` | Password input | Masked in every log line |

To add a select field in the visual designer, open **Params**, add a parameter, set its type to
**Select (dropdown)** and enter the options. In YAML:

```yaml
params:
  - name: environment
    type: select
    options: [dev, staging, production]
    default: staging
```

`default` fills the value when none is given; `required: true` refuses to start without one.

## Where values come from

| Started by | Values |
|---|---|
| Run dialog | What the user entered |
| API | The `params` object in the request (see [Triggers](/docs/triggers#manual-runs-and-the-api)) |
| Schedule | The schedule's `params` (see [Schedules](/docs/schedules)), then defaults |
| Push, PR, poll, upstream | Defaults |
| Re-run | The same values as the original run |

Undeclared parameters passed through the API are kept and readable too, which helps scripts.
Every run's values are shown on its **Parameters** tab.
