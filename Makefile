.PHONY: all web build test dev run docker docker-save clean production

all: web build

web:
	cd web && npm ci && npm run build

build:
	go build -trimpath -ldflags "-s -w" -o bin/goose ./cmd/goose

test:
	go test ./...
	cd web && npx tsc -b

# Backend on :8080 (UI proxied by Vite on :5173 with hot reload).
dev:
	GOOSE_ADMIN_USER=admin GOOSE_ADMIN_PASSWORD=admin1234 go run ./cmd/goose server --data ./goose-data &
	cd web && npm run dev

run: all
	./bin/goose server

# Docker image. Override: make docker IMAGE=registry/plumber TAG=1.2.0 PLATFORM=linux/arm64
IMAGE    ?= ntoric/plumber
TAG      ?= latest
PLATFORM ?= linux/amd64

docker:
	docker buildx build --platform $(PLATFORM) --load -t $(IMAGE):$(TAG) .
	@docker image ls $(IMAGE):$(TAG)

# Docker deploy folder: ./production-docker holds the image file, docker-compose.yml
# and .env.example. Copy it to the server, `docker load < plumber-image.tar.gz`,
# then `docker compose up -d` (see its README.md).
docker-save: docker
	rm -rf ./production-docker
	mkdir -p production-docker
	docker save $(IMAGE):$(TAG) | gzip > production-docker/plumber-image.tar.gz
	cp deploy/docker/docker-compose.yml deploy/docker/.env.example deploy/docker/README.md production-docker/
	sed -i.bak 's|^PLUMBER_IMAGE=.*|PLUMBER_IMAGE=$(IMAGE):$(TAG)|' production-docker/.env.example && rm production-docker/.env.example.bak
	@echo "Ready: production-docker/ ($(IMAGE):$(TAG), $(PLATFORM))"

# Production package: ./production holds everything needed on the server.
# Copy the folder over and run ./run.sh start. Another target platform:
#   make production GOARCH=arm64
GOOS   ?= linux
GOARCH ?= amd64

production: web
	rm -rf ./production
	mkdir -p production
	CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) go build -trimpath -ldflags "-s -w" -o production/goose ./cmd/goose
	cp deploy/goose.env.example deploy/run.sh deploy/goose.service deploy/README.md production/
	chmod +x production/goose production/run.sh
	echo "$(GOOS)/$(GOARCH) built $$(date -u +%Y-%m-%dT%H:%M:%SZ)" > production/VERSION
	tar -czf production.tar.gz production
	@echo "Ready: production/ and production.tar.gz ($(GOOS)/$(GOARCH))"

clean:
	rm -rf bin web/dist/assets web/dist/index.html ./production production.tar.gz ./production-docker
