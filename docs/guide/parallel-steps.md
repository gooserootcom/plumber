---
title: Parallel steps
section: pipelines
order: 45
summary: Run several steps of one job at the same time, in the same workspace.
---

Jobs already run in parallel, but each job starts from a fresh workspace and has to check out and
install dependencies again. A **parallel group** runs several steps of *one* job at the same time,
sharing the workspace that earlier steps prepared:

```yaml
jobs:
  checks:
    image: node:22
    steps:
      - npm ci                      # runs once
      - name: Checks
        parallel:                   # these three start together
          - npm run lint
          - npm run typecheck
          - name: Unit tests
            run: npm test
            retry: 1
      - npm run build               # waits for the whole group
```

## How a group behaves

- Every step in the group starts at the same time, in the same workspace and executor (shell or
  container). The next step after the group waits until all of them finish.
- Each child keeps its own options: `name`, `if`, `env`, `retry`, `timeout`, `workdir`,
  `continue_on_error`, and `uses:` plugins.
- `env` and `workdir` set on the group apply to every child. A child's own values win.
- `if` on the group decides whether the group runs at all. A child's `if` is checked when the group
  starts.
- The group fails when any child fails, unless that child has `continue_on_error: true`. Set
  `continue_on_error: true` on the group to let the job carry on regardless.

## Stop early with fail_fast

By default all children run to completion, so you see every failure at once. With `fail_fast`, the
first failure cancels the rest:

```yaml
- parallel:
    - ./slow-integration-tests.sh
    - ./quick-smoke-test.sh
  fail_fast: true
```

Cancelled children show as **cancelled**; the job error names the step that actually failed.

## Logs

Each child gets its own section in the job log, tagged with the group name (`∥ Checks`), in the
order the steps are written. Because the steps run at the same time, a child's output appears when
it and the children above it have finished, rather than line by line.

## Sharing data

- Children share the workspace, so files one writes are visible to the others. Avoid two children
  writing the same file.
- Variables a child exports with `$GOOSE_ENV`, and outputs written to `$GOOSE_OUTPUT`, are available
  to the steps *after* the group (not to sibling children).

## Rules

- Groups can't be nested.
- A group itself can't have `run`, `uses`, `with`, `retry` or `timeout`; set those on its children.
- `fail_fast` is only valid on a group.

In the visual designer, choose **Add step → Parallel group**.

## When to use jobs instead

Use separate jobs when the work needs different images, different agents (`runs_on`), its own
approval, or must survive an agent failure through job `retry`. Use a parallel group when the work
shares one prepared workspace and you want to avoid repeating checkout and installs.
