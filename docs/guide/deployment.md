---
title: Deploying Plumber
section: admin
order: 10
summary: Production installs with Docker Compose or systemd, configuration, data, backups and upgrades.
---

## Docker Compose

`make docker-save` produces a `production-docker/` folder with the image, `docker-compose.yml` and
`.env.example`. On the server:

```bash
docker load < plumber-image.tar.gz        # only if the image file is included
cp .env.example .env && vi .env
sudo mkdir -p /opt/plumber/data           # PLUMBER_DATA_DIR from .env
docker compose up -d
docker compose logs -f
```

`PLUMBER_DATA_DIR` is mounted at the same path inside the container on purpose: job containers run
on the host Docker and mount their workspace by that path. Mounting `/var/run/docker.sock` gives
Plumber control of the host Docker; remove it if no pipeline uses container images.

## Binary with systemd

`make production` builds a static Linux binary (UI included) into `production/` and
`production.tar.gz`. The server needs `git`, plus `docker` for container jobs.

```bash
cp goose.env.example goose.env          # then edit
./run.sh start                          # also: stop | restart | status | logs | foreground

# or with systemd
sudo mv production /opt/plumber
sudo cp /opt/plumber/goose.service /etc/systemd/system/plumber.service
sudo systemctl daemon-reload && sudo systemctl enable --now plumber
journalctl -u plumber -f
```

Build for another architecture with `make production GOARCH=arm64`.

## Configuration

| Flag | Env | Default | Purpose |
|---|---|---|---|
| `--addr` | `GOOSE_ADDR` | `:8080` | Listen address |
| `--data` | `GOOSE_DATA` | `./goose-data` | Data directory |
| `--url` | `GOOSE_URL` | | Public URL for webhooks, commit statuses, notifications, badges and agent setup |
| `--builtin-capacity` | | `4` | Jobs on the built-in agent (`0` = off) |
| `--builtin-labels` | `GOOSE_BUILTIN_LABELS` | | Extra labels for the built-in agent |
| `--log-level` | `GOOSE_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| | `GOOSE_ADMIN_USER`, `GOOSE_ADMIN_PASSWORD` | | Create the admin on first start |
| | `GOOSE_MASTER_KEY` | | Secret encryption key (else `master.key` is generated) |
| | `GOOSE_SECRETS_CACHE_TTL` | `5m` | Cache for [external secrets](/docs/secrets#external-secret-managers) |

Put Plumber behind a reverse proxy (nginx, Caddy, Traefik) for TLS. Live logs use server-sent
events, so disable response buffering for `/api/` (nginx: `proxy_buffering off;`).

## Data and retention

Everything lives in the data directory: `goose.db` (SQLite), `master.key`, logs, artifacts and the
built-in agent's workspaces and caches. **Settings → Storage** sets how long runs, artifacts, job
caches and Docker images are kept (by default 200 runs per pipeline, caches unused for 14 days,
built images for 7 days). The same page shows disk usage and cleans by hand. See
[Storage & cleanup](/docs/storage).

## Backups

Stop the server (or use `sqlite3 goose.db ".backup backup.db"` while it runs) and copy the data
directory. Always keep `master.key`, or the same `GOOSE_MASTER_KEY`, with the database. Without it,
stored secrets can't be decrypted.

## Upgrading

Replace the binary (or image) and restart. Keep the data directory: database migrations run
automatically on start.

## Health and monitoring

- `GET /healthz` returns `ok`, for load balancers.
- `GET /api/metrics` serves Prometheus metrics (authenticate with an API token). See
  [REST API](/docs/api).
