---
title: Storage & cleanup
section: admin
order: 15
summary: What builds leave on disk, the automatic cleanup policy, and cleaning caches, artifacts and Docker images by hand.
---

## What a build leaves on disk

| What | Where | Removed |
|---|---|---|
| Workspace (checkout, temp files) | agent: `work/jobs/<job>` | When the job ends. Workspaces left by a crash are removed by cleanup after 6 hours |
| Job log | server: `logs/` | With its run (run retention) |
| Artifacts | server: `artifacts/<run>` | With their run, or earlier by artifact age or the size limit |
| Job caches (`cache:`) | agent: `work/cache/<pipeline>` | When unused for the cache age, or least recently used first over the cache limit |
| SonarQube / Trivy caches | agent: `work/cache/sonar`, `work/cache/trivy` | Only by hand. They are reused and stay about the same size |
| Images built by `docker-build` | agent's Docker host | After the Docker image age (deferred removal) |
| Dangling layers, build cache | agent's Docker host | After the Docker image age |
| Stopped Plumber containers | agent's Docker host | At each cleanup, once stopped for an hour |

The server's own files are under its data directory. The built-in agent uses `work/` inside it.
Remote agents use their `--work` directory.

## Automatic cleanup

**Settings → Storage → Automatic cleanup** runs every hour, and five minutes after the server
starts. The server applies run and artifact retention. Every agent applies the cache and Docker
rules on its own host: the built-in agent in the server process, remote agents after the server
sends them the policy in its heartbeat reply.

| Setting | Default | Effect |
|---|---|---|
| Runs to keep per pipeline | 200 | Older finished runs are deleted with their logs and artifacts. `0` keeps every run |
| Delete artifacts after (days) | 0 | Artifacts older than this are deleted. The run and its log stay. `0`: kept as long as the run |
| Artifact storage limit (GB) | 0 | Above this total, the oldest artifacts are deleted first. `0`: no limit |
| Delete unused job caches after (days) | 14 | A cache tarball not restored or saved for this long is deleted. `0`: never by age |
| Job cache limit per agent (GB) | 0 | Least recently used caches are deleted until the agent is under the limit. `0`: no limit |
| Remove Docker images after (days) | 7 | Images built by `docker-build`, dangling layers and build cache older than this are removed. `0`: never |

Only artifacts of finished runs are deleted. A run that is still going keeps everything.

### Docker images

`docker-build` labels every image it builds `goosecicd=image`. Images are removed *some days after
they are built*, not at the end of the job. Later jobs and pipelines can still run, scan or push
a recent image, and the layer cache keeps rebuilds fast. Cleanup runs:

```sh
docker container prune -f --filter label=goosecicd --filter until=1h
docker image prune -a -f --filter label=goosecicd=image --filter until=<days>
docker image prune -f --filter until=<days>      # dangling layers
docker builder prune -f --filter until=<days>    # build cache
```

Docker never removes an image a container still uses. Images pulled for `image:` jobs, services
and tool plugins are left alone, because jobs need them again. Clean them by hand if needed (see
below). Images built before this version have no label, so only the dangling and build-cache
rules apply to them.

## Clean by hand

**Settings → Storage → Clean now** (admins). Choose any of:

- **Artifacts of finished runs**: all of them, or those older than N days. They are deleted
  right away on the server. Runs and logs stay.
- **Job caches**: the next run of each pipeline is a cache miss.
- **SonarQube and Trivy caches**: downloaded again on next use.
- **Leftover workspaces** of jobs that are not running.
- **Docker**: images built by Plumber, dangling layers, build cache and stopped Plumber containers,
  of any age.
- **Docker, every unused image**: also images pulled from registries and images other tools on
  the host keep. Use it when the disk is full.

Pick all agents or one agent. The built-in agent starts at once. A remote agent picks the request
up on its next heartbeat, within about 20 seconds. An offline agent cleans when it reconnects, as
long as the server has not restarted in between. Jobs running at that moment keep their
workspaces and caches.

The **Agents** table shows each agent's cache, workspace and Docker usage, free disk, and the
result of the last cleanup. Hover it for details. Agents report usage every 15 minutes and after
each cleanup. Every manual clean is recorded in the audit log as `storage.clean`.

The same actions are available over the API: `GET /api/storage` and `POST /api/storage/clean`
(see [API](/docs/api)).
