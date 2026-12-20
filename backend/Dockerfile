# syntax=docker/dockerfile:1

# One image with two programs: the API (/api, the default) and the worker
# (/worker). On Render the API runs the worker inside itself (WORKER_EMBEDDED);
# in docker compose a second container runs /worker. See ADR 0019.

# ---------- Stage 1: build ----------
# Same Go version as backend/go.mod, so no toolchain download at build time.
FROM golang:1.26.12 AS build

WORKDIR /src

# Copy only the dependency files first: this layer is cached until
# go.mod or go.sum change, so rebuilds after a code change are fast.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Commit hash of this build, reported by /healthz. "dev" when not provided.
ARG VERSION=dev

# CGO_ENABLED=0 -> static binaries, with no dependency on the system libraries.
# -trimpath removes local file paths from the binary.
# -s -w strips debug info, which makes the binary smaller.
# -X main.version=... stores the version inside the binary.
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/ ./cmd/api ./cmd/worker

# The folder of the "local" storage (development). Made here so that the runtime
# image, which has no shell, can copy it with the right owner (see below).
RUN mkdir -p /data/uploads

# ---------- Stage 2: runtime ----------
# Debian slim, and not distroless, because the worker runs pdftotext (Poppler)
# and that needs a package manager to install. This replaced distroless in
# ADR 0019. Debian 13 is the same family as the old image.
FROM debian:trixie-slim

# poppler-utils gives pdftotext. ca-certificates is needed to trust the HTTPS of
# R2 (and any other TLS service): the distroless image had it, Debian slim does
# not, and --no-install-recommends would skip it. prlimit (to cap the memory of one extraction)
# is already part of the base image (util-linux). --no-install-recommends and the
# cleanup of the package lists keep the image small. Then a user with no login
# and no shell, with the id 65532 that "nonroot" had in the distroless image.
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates poppler-utils \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --gid 65532 nonroot \
    && useradd --uid 65532 --gid 65532 --no-create-home --shell /usr/sbin/nologin nonroot

COPY --from=build /out/api /api
COPY --from=build /out/worker /worker

# A new Docker volume copies the owner of this folder, so the API and the worker
# (both user 65532) can write to it. Unused in production, where the files live
# in R2.
COPY --from=build --chown=65532:65532 /data/uploads /data/uploads

# Documentation only: the API listens on 8080 (set in cmd/api/main.go).
EXPOSE 8080

USER nonroot:nonroot

# Exec form: the Go binary is PID 1 and receives SIGTERM from "docker stop",
# which triggers the graceful shutdown. The default program is the API; docker
# compose overrides it with entrypoint: ["/worker"] for the worker container.
ENTRYPOINT ["/api"]
