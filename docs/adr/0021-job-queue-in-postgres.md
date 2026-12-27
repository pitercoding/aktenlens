# 0021. Job queue in Postgres

Status: accepted

## Context

Phase 3 needs background work: extract the text of a PDF after the upload, and
later analyze it with an AI model (Phase 4). The project already has Postgres,
runs on free tiers, and has no budget or reason for a second system to operate.
The queue must be safe with several workers, survive crashes, and never leak a
job of one tenant to another.

## Decision

- **The queue is the `jobs` table.** No broker (Redis, RabbitMQ, SQS).
- **Taking a job:** one statement, `UPDATE ... WHERE id = (SELECT ... FOR UPDATE
  SKIP LOCKED LIMIT 1)`. A second worker skips rows another one has locked, so
  two workers never get the same job. A test with many workers checks it.
- **States:** `queued`, `running`, `succeeded`, `dead`. A failed attempt that
  will be retried goes back to `queued`, so there is no `failed` state. `dead`
  is the dead-letter: too many attempts, or an error that retrying cannot fix.
- **Retries with backoff:** 5 attempts, a delay of 30 s that doubles up to 30
  min, with jitter between half and full of that value so retries do not
  arrive together. `run_after` holds the next try.
- **Permanent errors skip the retries** (`jobs.ErrPermanent`): the job goes
  straight to `dead`.
- **Idempotency:** `idempotency_key` is unique, in the form
  `<kind>:<document id>`. `Enqueue` is `ON CONFLICT DO NOTHING` and tells the
  caller if it created a job. Asking twice is safe.
- **The job is created in the caller's transaction.** `Enqueue` takes a
  `*store.Queries`, so the upload saves the document, the audit entry and the
  job together, or none of them.
- **Stuck jobs:** a worker that dies leaves its job `running`. A reaper (every
  minute and at start) takes back jobs locked for more than 10 minutes: to
  `queued`, or to `dead` if they have no attempts left.
- **Tenant isolation:** every query takes `tenant_id`, with two deliberate
  exceptions that serve the whole queue and have no user: taking the next job
  and the reaper. The job carries its `tenant_id`, and everything after
  uses it. A composite foreign key `(document_id, tenant_id)` makes a job of
  tenant A about a document of tenant B impossible even with a bug. Deleting a
  document deletes its jobs (right to erasure).
- **At-least-once.** A job can run twice (a crash after the work, before the
  result). Handlers must be safe to repeat; the extraction is (ADR 0022).

## Alternatives considered

- **Redis or a cloud queue:** more moving parts, more cost, and the job and the
  document could not be created in one transaction.
- **`LISTEN/NOTIFY` instead of polling:** lower latency, but it does not
  survive Neon's sleeping connections well, and polling every few seconds is
  enough for this load.
- **A library (River, goque...):** the stack decision forbids new dependencies
  without a reason, and the queue here is small enough to read in one sitting,
  which is the point of the project.
- **Run in the request (no queue):** a slow or crashing PDF would hold or kill
  the request, and there would be no retry.

## Consequences

- Polling costs a query every few seconds per worker, even when idle. It also
  keeps the free Neon database awake while the API is awake.
- Throughput is limited by Postgres. For thousands of documents a day this is
  not a problem; the interface (`Enqueue`, `Claim`, `Complete`, `Fail`) is
  small enough to swap later.
- A job that is `succeeded` stays in the table. A cleanup of old rows is not
  done yet.
