# 0003. Ship the API in a distroless, non-root image

Status: superseded by [0019](0019-embedded-worker-and-debian-image.md) (the runtime image is now Debian slim, because the worker needs Poppler). Everything else here still holds: multi-stage build, static binary, non-root user, exec-form entrypoint, Trivy in CI.

## Context

The API is a single static Go binary. The container image is part of the
attack surface, and a smaller image has fewer packages to patch.

## Decision

- Multi-stage Dockerfile: build with `golang`, run in
  `gcr.io/distroless/static-debian13:nonroot`.
- Build with `CGO_ENABLED=0` so the binary is static.
- Run as the `nonroot` user, with `ENTRYPOINT` in exec form so the process
  is PID 1 and receives SIGTERM (needed for graceful shutdown).
- Scan the image with Trivy in CI and fail on fixable CRITICAL findings.

## Alternatives considered

- **alpine:** small and has a shell, but still has a package manager and
  more things that can have vulnerabilities.
- **scratch:** smallest, but no CA certificates or timezone data, and
  no non-root user set up.
- **Full Debian or Ubuntu:** easiest to debug, but large and noisy in scans.

## Consequences

- No shell in the image: debugging is done with logs, not `docker exec`.
- Very few CVEs, so Trivy results stay quiet and useful.
- The image works on any platform that runs containers (Render today).
