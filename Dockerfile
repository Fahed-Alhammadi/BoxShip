# syntax=docker/dockerfile:1

# --- Stage 1: build the React UI (runs natively on the build host) ---
FROM --platform=$BUILDPLATFORM node:24-alpine AS ui
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY web/ ./
# The About page bundles BoxShip's own license (web/src/pages/LicensePages.tsx).
COPY LICENSE /src/LICENSE
# vite writes to ../internal/webui/dist, i.e. /src/internal/webui/dist
RUN npm run build

# --- Stage 2: build the Go binary (cross-compiled, no cgo) ---
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=ui /src/internal/webui/dist ./internal/webui/dist
# License texts of the Go code in the binary, shown under About → Third-party licenses.
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go run ./scripts/notices > internal/webui/dist/licenses/go.txt
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath \
      -ldflags "-s -w -X github.com/fahed-alhammadi/boxship/internal/version.Version=${VERSION}" \
      -o /out/boxship ./cmd/boxship

# --- Stage 3: the Docker command line (static binaries, copied below) ---
FROM docker:29-cli AS dockercli

# --- Stage 4: runtime image ---
# Debian, for its C library (glibc): the GPU readings helper runs the host's
# nvidia-smi, which the NVIDIA runtime puts into the container and which needs it.
FROM debian:13-slim
# setpriv (util-linux, part of the base image): the entrypoint drops from root to PUID:PGID with it.
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates tzdata \
 && rm -rf /var/lib/apt/lists/*
# docker and its compose plugin run stack deploys (`docker compose`);
# buildx lets compose build images for stacks with `build:`.
COPY --from=dockercli /usr/local/bin/docker /usr/local/bin/docker
COPY --from=dockercli /usr/local/libexec/docker/cli-plugins/docker-compose /usr/local/libexec/docker/cli-plugins/docker-buildx /usr/local/libexec/docker/cli-plugins/
COPY --from=build /out/boxship /usr/local/bin/boxship
COPY --chmod=755 docker/entrypoint.sh /usr/local/bin/entrypoint.sh

# Every build carries its version and title (not only CI tag builds): the
# self-update check reads the version, and the updater helper checks the
# title and source before it touches a BoxShip container.
ARG VERSION=dev
LABEL org.opencontainers.image.title="BoxShip" \
      org.opencontainers.image.description="Self-hosted Docker manager with an embedded web UI" \
      org.opencontainers.image.source="https://github.com/Fahed-Alhammadi/BoxShip" \
      org.opencontainers.image.version=$VERSION

# Internal defaults, so docker-compose.yaml and .env stay short.
ENV BOXSHIP_LISTEN=:8080 \
    BOXSHIP_DATA_DIR=/data \
    BOXSHIP_DOCKER_HOST=unix:///var/run/docker.sock \
    BOXSHIP_STACKS_DIR=/opt/boxship/stacks

# Starts as root, prepares /data (and the stacks folder when mounted) and drops to PUID:PGID (docker/entrypoint.sh).
VOLUME /data
EXPOSE 8080
# Both modes: the server answers GET /api/health; an agent refreshes
# /tmp/boxship-agent.json every 15 s (healthy while its loop runs).
HEALTHCHECK --interval=30s --timeout=5s CMD ["boxship","healthcheck"]
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]
CMD ["server"]
