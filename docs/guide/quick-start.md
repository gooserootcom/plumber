---
title: Quick start
section: start
order: 20
summary: Start a server from source or Docker and create the admin account.
---

## Start the server

**With Docker** (the simplest way):

```bash
docker run -d -p 8080:8080 \
  -v goose-data:/data \
  -v /var/run/docker.sock:/var/run/docker.sock \
  goosecicd/goose
```

Mounting the Docker socket lets jobs that set `image:` start containers. Leave it out if no
pipeline uses container images.

**From source** (needs Go 1.26+ and Node 20+):

```bash
make all              # builds the UI, then bin/goose with the UI embedded
./bin/goose server    # http://localhost:8080
```

For a production install (systemd, Docker Compose, upgrades), see [Deploying Plumber](/docs/deployment).

## Create the admin account

Open the server in a browser. On a new server the first screen creates the administrator account.
To skip that screen, start the server with `GOOSE_ADMIN_USER` and `GOOSE_ADMIN_PASSWORD` set.

## Point Plumber at its public address

If Git hosts, reviewers or chat tools will open links to Plumber, start it with
`--url https://ci.example.com` (or `GOOSE_URL`). That address is used in webhook URLs, commit
statuses, notifications and badges.

## Try a pipeline without the server

The same binary runs a pipeline on your machine. It copies the current directory into a temporary
workspace:

```bash
goose validate goose.yml          # check syntax and the job graph
goose run goose.yml --job test    # run one job (and its matrix entries)
```

Next: [Your first pipeline](/docs/first-pipeline).
