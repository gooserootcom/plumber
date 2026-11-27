# Plumber by Gooseroot — production package

This folder is self-contained: the `goose` binary already includes the web UI.

## Contents

| File | Purpose |
|---|---|
| `goose` | Server binary (Linux, static) |
| `goose.env.example` | Configuration template |
| `run.sh` | Start/stop script (no systemd needed) |
| `goose.service` | systemd unit (optional) |

## Server requirements

- Linux on the architecture this package was built for (see `VERSION`)
- `git` (to clone repositories)
- `docker` (only for pipelines that use container images)

## Quick start

```bash
cp goose.env.example goose.env   # then edit goose.env
./run.sh start                   # also: stop | restart | status | logs | foreground
```

Open `GOOSE_URL` (default port 8080) in a browser.

## Run with systemd

```bash
sudo mv plumber-folder /opt/plumber
sudo cp /opt/plumber/goose.service /etc/systemd/system/plumber.service
sudo systemctl daemon-reload
sudo systemctl enable --now plumber
journalctl -u plumber -f
```

## Upgrading

Replace only the `goose` binary and restart. Keep `goose.env` and `goose-data/`:
`goose-data/` holds the database, logs and the secrets key (`master.key`).
