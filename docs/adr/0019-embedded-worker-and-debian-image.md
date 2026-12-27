# 0019. Run the worker inside the API, in a Debian slim image

Status: accepted (supersedes [0003](0003-distroless-image.md))

## Context

Phase 3 adds a job queue and a worker that extracts text from PDFs with
`pdftotext` (Poppler). Two facts collide:

- Production is one free Render service (512 MB RAM, ephemeral disk). A second
  service for the worker is not available on the free plan.
- The API image was distroless (ADR 0003): no shell, no package manager. Poppler
  cannot be installed there.

## Decision

- **One image, two programs.** `backend/Dockerfile` builds `/api` and `/worker`.
  The default entrypoint is `/api`. `docker compose` runs a second container with
  `entrypoint: ["/worker"]`, so local development keeps API and worker separate.
- **Runtime image: `debian:trixie-slim` + `poppler-utils`**, user `nonroot`
  (uid/gid 65532, the same id as before, so volumes keep working).
- **The worker runs inside the API in production** (`WORKER_EMBEDDED=true`).
  `cmd/api` starts `worker.Pool` next to the HTTP server and stops both from the
  same signal: HTTP gets 8 s, the pool 25 s, at the same time, inside the 30 s
  that Render allows. If the HTTP server fails by itself, the pool is stopped too.
- **The assembly lives in `internal/worker`** (`worker.New`, `worker.NewPDFExtractor`),
  so `cmd/api` and `cmd/worker` cannot drift apart.
- **Memory cap for each extraction** (`WORKER_PDF_MEMORY_MB`): `pdftotext` runs as
  `prlimit --data=<bytes> -- pdftotext ...`. Measured on 10 MiB / 380-page and
  5.3 MiB / 200-page PDFs: they need less than 16 MiB, so the recommended value
  is 128 MiB (about 8x headroom). Below 8 MiB the tool fails with exit 134
  (`bad_alloc`) or 127 (cannot start), which is an ordinary error and the job is
  retried. Default `0` (off), because `prlimit` only exists on Linux. In the image
  and on Render the value is set explicitly to 128.
- On Render use `WORKER_CONCURRENCY=1`: one extraction at a time keeps the peak
  memory small. Measured: the API with the embedded worker used about 62 MiB
  after extracting a PDF.

## Alternatives considered

- **Keep distroless and copy `pdftotext` with its libraries into it:** works, but
  the libraries (poppler, freetype, fontconfig, ...) must be tracked by hand, and
  nobody patches them. Rejected: more risk than the shell it removes.
- **Separate worker image (the first attempt):** clean, but Render's free plan
  has one service, and two images double the scanning and the release work.
- **Another PDF library in Go:** no new dependency was allowed, and the Go options
  read PDFs worse than Poppler.
- **A paid second service:** against the goal of a zero-cost portfolio project.

## Consequences

- The image has a shell and a package manager again. It went from 24 MB to about
  200 MB, and Trivy is noisier. CI keeps failing only on fixable CRITICAL findings.
  Dependabot and rebuilds keep Poppler up to date.
- **Secrets nuance:** `pdftotext` opens untrusted files. A bug in it could read the
  parent's environment (`DATABASE_URL`, R2 keys) because it runs as the same user.
  This is true for any option, since a separate worker also needs those secrets.
  Mitigations: `childEnv` gives the child an allowlisted environment, no shell,
  timeout, page, input and output caps, the memory cap above, a non-root user, and
  an up-to-date Poppler.
- Jobs only run while the API is awake. The free plan sleeps after 15 minutes
  without requests, and queued jobs wait until the next wake-up. While awake, the
  worker's polling keeps the Neon database awake too.
- A missing `pdftotext` (or `prlimit`, when a cap is set) stops the program at
  startup, and `WORKER_EMBEDDED=true` without a storage does the same.
- Both programs must be released together, which is automatic: they are the same image.
