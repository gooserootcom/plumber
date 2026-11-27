---
title: Schedules
section: pipelines
order: 30
summary: Cron schedules with timezones, per-schedule branches and parameters, catch-up after downtime, and repository polling.
---

## Cron schedules

```yaml
on:
  cron:
    - "0 2 * * *"                          # every night at 02:00, server time
    - "@hourly"
```

Expressions have five fields: minute, hour, day of month, month, day of week. Descriptors such as
`@daily`, `@weekly` and `@every 30m` work too. Invalid expressions are rejected when the pipeline
is saved, with the position of the bad entry (`on.cron[1]: invalid schedule …`).

## Timezones

By default schedules follow the server's timezone. Set one for every schedule, or per entry:

```yaml
on:
  timezone: Europe/Berlin                  # default for all entries below
  cron:
    - "0 2 * * *"                          # 02:00 Berlin time, daylight saving included
    - schedule: "0 9 * * 1-5"
      timezone: Asia/Kolkata               # this entry: 09:00 India time on weekdays
```

Use IANA names (`America/New_York`, `UTC`). Timezone data is built into Plumber, so this works on
minimal container images too.

## Branch and parameters per schedule

The long form of an entry can build another branch or pass [parameters](/docs/parameters):

```yaml
params:
  - { name: suite, type: choice, options: [quick, full] }

on:
  cron:
    - schedule: "0 3 * * *"
      branch: develop
      params: { suite: full }              # the nightly run is the full suite
```

Without `branch`, a scheduled run builds the pipeline's default branch.

## Catching up after downtime

If the server is stopped or restarting when a slot passes, that run is normally skipped. With
`catch_up: true`, Plumber runs the schedule **once** when it comes back, no matter how many slots
were missed:

```yaml
on:
  cron:
    - { schedule: "0 1 * * *", timezone: UTC, catch_up: true }   # never skip the backup
```

The catch-up run shows the actor **cron (missed run)**. Plumber remembers when each schedule last
fired. The first time it sees a schedule (and after you change its expression or timezone) it only
records the time, so adding `catch_up` never starts a run straight away.

## Seeing what's scheduled

The pipeline's **Triggers & webhooks** tab lists every schedule with its timezone, the next three
fire times in that timezone, and when it last fired. Runs started by a schedule show the trigger
`cron`. A paused pipeline skips its schedules.

## Polling for new commits

When the Git host can't reach Plumber to deliver webhooks, poll instead:

```yaml
on:
  poll: 5m              # an interval (minimum 1m)…
  # poll: "*/10 * * * *" # …or a cron expression
```

Plumber checks the default branch's head commit and starts a run when it changes. The first check
only records the current commit.
