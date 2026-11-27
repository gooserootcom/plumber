# Plumber by Gooseroot — Docker deployment

## Files

| File | Purpose |
|---|---|
| `docker-compose.yml` | Production service definition |
| `.env.example` | Settings template (copy to `.env`) |
| `plumber-image.tar.gz` | The image, if this folder came from `make docker-save` |

## Start

```bash
docker load < plumber-image.tar.gz          # only if the image file is included
cp .env.example .env && vi .env
sudo mkdir -p /opt/plumber/data             # the PLUMBER_DATA_DIR from .env
docker compose up -d
docker compose logs -f
```

## Upgrade

Load or pull the new image, then `docker compose up -d`. Data in `PLUMBER_DATA_DIR` is kept.

## Notes

- `PLUMBER_DATA_DIR` is mounted at the same path inside the container on purpose:
  job containers run on the host Docker and mount their workspace by that path.
- Mounting `/var/run/docker.sock` gives Plumber control of the host Docker.
  Remove that line if no pipeline uses container images.
