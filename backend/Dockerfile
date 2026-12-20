# syntax=docker/dockerfile:1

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

# CGO_ENABLED=0 -> static binary (the final image has no libc).
# -trimpath removes local file paths from the binary.
# -s -w strips debug info, which makes the binary smaller.
# -X main.version=... stores the version inside the binary.
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/api ./cmd/api

# The folder of the "local" storage (development). Made here so that the runtime
# image, which has no shell, can copy it with the right owner (see below).
RUN mkdir -p /data/uploads

# ---------- Stage 2: runtime ----------
# distroless: no shell, no package manager. "nonroot" runs as uid 65532.
FROM gcr.io/distroless/static-debian13:nonroot

COPY --from=build /out/api /api

# A new Docker volume copies the owner of this folder, so the API (user 65532)
# can write to it, and so can the worker, which uses the same id. Unused in
# production, where the files live in R2.
COPY --from=build --chown=65532:65532 /data/uploads /data/uploads

# Documentation only: the API listens on 8080 (set in cmd/api/main.go).
EXPOSE 8080

USER nonroot:nonroot

# Exec form: the Go binary is PID 1 and receives SIGTERM from "docker stop",
# which triggers the graceful shutdown.
ENTRYPOINT ["/api"]
