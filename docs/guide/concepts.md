---
title: Core concepts
section: start
order: 40
summary: Pipelines, runs, jobs, steps, agents and the other terms used in these docs.
---

| Term | Meaning |
|---|---|
| **Pipeline** | A configured project: a name, an optional repository, and a `goose.yml`. The file is stored *inline* in Plumber or read from the repository on every run. |
| **Run** | One execution of a pipeline, numbered `#1`, `#2`, … per pipeline. It records the trigger, commit, parameters and the exact configuration it used. |
| **Trigger** | What starts a run: push, pull request, tag, schedule, SCM poll, upstream pipeline, API call or the **Run pipeline** button. |
| **Job** | A unit of work that runs on one agent in one fresh workspace. Jobs without `needs` between them run at the same time. |
| **Matrix** | A job copied once per combination of values, such as `node: [20, 22]`. Each copy is its own job. |
| **Step** | One command (`run:`) or plugin call (`uses:`) inside a job. Steps run in order, unless they are in a [parallel group](/docs/parallel-steps). |
| **Executor** | Where a job's steps run: the agent's shell, or a Docker container when the job sets `image:`. |
| **Agent** | A process that leases jobs and runs them. The server has a built-in agent; `goose agent` adds more machines. |
| **Labels** | Tags on agents (`linux`, `gpu`). A job's `runs_on` lists labels its agent must have. |
| **Outputs** | Key/value results a job publishes for the jobs that `need` it. |
| **Artifact** | A file kept after a run and downloadable from the run page. |
| **Cache** | Files saved after a successful job and restored by later runs with the same key. |
| **Approval gate** | A job that waits until an authorised user approves it. |
| **Secret** | An encrypted value, or a reference to Vault, AWS or GCP, available as `${{ secrets.NAME }}` and masked in logs. |
| **Plugin** | A reusable step: built-in, a custom manifest, or a Jenkins plugin through the bridge. |

## Statuses

Runs, jobs and steps share one set of statuses:

| Status | Meaning |
|---|---|
| `pending` | Waiting for dependencies |
| `queued` | Ready, waiting for an agent with free capacity |
| `running` | Executing |
| `waiting` | Stopped at an approval gate |
| `success` / `failed` | Finished |
| `cancelled` | Stopped by a user, a timeout, a newer run (`cancel_previous`) or `fail_fast` |
| `skipped` | Its `if:` condition was false, or an earlier failure meant it never ran |
