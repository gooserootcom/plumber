# Plumber by Gooseroot. Build with `make docker` (see .dockerignore for what's sent).

# ---- UI ----
FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# ---- binary (cross-compiled on the build host, no emulation needed) ----
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w" -o /goose ./cmd/goose

# ---- runtime: git + docker CLI so jobs can clone and use containers ----
FROM alpine:3.20
RUN apk add --no-cache git openssh-client bash ca-certificates docker-cli docker-cli-buildx tzdata
COPY --from=go /goose /usr/local/bin/goose
ENV GOOSE_DATA=/data
VOLUME /data
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1
ENTRYPOINT ["goose"]
CMD ["server"]
