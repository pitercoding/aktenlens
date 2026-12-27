# 0023. Worker pool and job handler rules

Status: accepted

## Context

The queue (ADR 0021) only hands out jobs. Something has to run them, decide
what a failure means for the document, and stop cleanly when the platform stops
the process (Render sends `SIGTERM`, then kills after 30 s).

## Decision

- **A pool of N goroutines** (`WORKER_CONCURRENCY`, 1 to 32, default 2). Each
  takes a job, runs the handler of its `kind`, and reports the result. With an
  empty queue they wait `WORKER_POLL_INTERVAL` (100 ms to 1 min, default 2 s).
  Production uses `WORKER_CONCURRENCY=1` for memory.
- **One `Handler` interface per kind** (`Handle(ctx, job) error`). An unknown
  kind goes to `dead`: a bug, and retrying cannot fix it.
- **A panic in a handler is a failed job**, not a dead process. Only the panic
  type is logged, never its value, which could hold document content.
- **Graceful shutdown:** when the context ends, workers stop taking jobs and
  running ones have 25 s to finish. A job cut at the limit stays `running`, and
  the reaper takes it back later, so nothing is lost. In the API, the HTTP
  server and the pool stop at the same time, and if the server fails by itself
  the pool is stopped too.
- **When the document becomes `failed`:** only on a final failure (a permanent
  error, or the last attempt). While retries remain the document stays
  `uploaded`. A canceled context (shutdown) never marks it.
- **Moves only forward, from the right status.** `uploaded` to `text_extracted`
  is an `UPDATE ... WHERE status = 'uploaded'`, so a repeated job cannot move a
  document back (this is what makes at-least-once safe).
- **The system leaves audit entries** `document.text_extracted` and
  `document.failed` with no user (`user_id` is `NULL`). The same transaction
  changes the status and writes the entry.
- **The `analyze` job came later (Phase 4).** It is queued where the extraction
  succeeds.
- **One assembly point** (`worker.New`), used by `cmd/worker` and by the API
  when `WORKER_EMBEDDED=true`.

## Alternatives considered

- **One goroutine per job, no limit:** a burst of uploads would exhaust the
  512 MB of a free server.
- **Mark the document `failed` on the first error:** a short database outage
  would show as a user-visible failure for work that would succeed on retry.
- **Let a panic crash the process:** one bad PDF would stop all jobs and all
  requests when the worker is embedded.

## Consequences

- The document status is the user's view of the queue, so it must be kept in
  step with the job in one place (the handler), not in many.
- A job that the reaper gives up on (three crashes) leaves its document
  `uploaded` with a `dead` job. This is rare and `reprocess` repairs it
  (ADR 0020).
- Jobs only run while the API is awake on the free plan (ADR 0019).
