-- Idempotent: if the key already exists, nothing is inserted and no row comes
-- back (pgx.ErrNoRows). The caller reads that as "this job already exists".
-- name: EnqueueJob :one
INSERT INTO jobs (tenant_id, document_id, kind, idempotency_key, traceparent)
VALUES (
        sqlc.arg(tenant_id),
        sqlc.arg(document_id),
        sqlc.arg(kind),
        sqlc.arg(idempotency_key),
        sqlc.narg(traceparent)
    ) ON CONFLICT (idempotency_key) DO NOTHING
RETURNING *;

-- Tenant-scoped.
-- name: GetJob :one
SELECT *
FROM jobs
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id);

-- The one query that does NOT filter by tenant_id, on purpose: a worker serves
-- every tenant and does not know which one comes next. The tenant_id comes
-- back inside the job, and every other query below uses it.
--
-- How it works: the inner SELECT picks the next ready job. FOR UPDATE locks
-- that row, and SKIP LOCKED makes a second worker skip rows that are already
-- locked instead of waiting. So two workers never get the same job. The outer
-- UPDATE then marks it running. No row means the queue has nothing ready.
-- name: ClaimJob :one
UPDATE jobs
SET status = 'running',
    locked_at = NOW(),
    attempts = attempts + 1,
    updated_at = NOW()
WHERE id = (
        SELECT id
        FROM jobs
        WHERE status = 'queued'
            AND run_after <= NOW()
        ORDER BY run_after,
            created_at
        LIMIT 1 FOR UPDATE SKIP LOCKED
    )
RETURNING *;

-- The three ways to finish an attempt. All are tenant-scoped and only touch a
-- job that is still running. The number of rows changed tells the caller if it
-- worked: 0 means the job was not running (or not found).
-- name: CompleteJob :execrows
UPDATE jobs
SET status = 'succeeded',
    locked_at = NULL,
    last_error = NULL,
    updated_at = NOW()
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id)
    AND status = 'running';

-- Back to the queue, to run again after run_after (the backoff).
-- name: RetryJob :execrows
UPDATE jobs
SET status = 'queued',
    locked_at = NULL,
    run_after = sqlc.arg(run_after),
    last_error = sqlc.arg(last_error)::text,
    updated_at = NOW()
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id)
    AND status = 'running';

-- Gave up: too many attempts, or an error that retrying cannot fix.
-- name: KillJob :execrows
UPDATE jobs
SET status = 'dead',
    locked_at = NULL,
    last_error = sqlc.arg(last_error)::text,
    updated_at = NOW()
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id)
    AND status = 'running';

-- For jobs stuck in "running" because their worker died. Like ClaimJob, it is
-- system-wide on purpose (no tenant_id): it is housekeeping for the whole
-- queue. A stuck job goes back to the queue, or to dead if it has no attempts
-- left. Returns how many jobs it changed.
-- name: ReapStaleJobs :execrows
UPDATE jobs
SET status = CASE
        WHEN attempts >= max_attempts THEN 'dead'
        ELSE 'queued'
    END,
    locked_at = NULL,
    run_after = NOW(),
    last_error = 'the worker stopped before finishing this job',
    updated_at = NOW()
WHERE status = 'running'
    AND locked_at < sqlc.arg(stale_before)::timestamptz;

-- Start a finished job over (reprocess). The row is reused, not copied: a
-- document has one job per kind, so "the job of this document is dead" always
-- means this document. Only a job that is done (succeeded) or gave up (dead)
-- can be restarted: a queued or running one is left alone, and 0 rows changed
-- tells the caller so. Tenant-scoped.
-- name: RequeueJob :execrows
UPDATE jobs
SET status = 'queued',
    attempts = 0,
    run_after = NOW(),
    locked_at = NULL,
    last_error = NULL,
    traceparent = sqlc.narg(traceparent),
    updated_at = NOW()
WHERE tenant_id = sqlc.arg(tenant_id)
    AND document_id = sqlc.arg(document_id)
    AND kind = sqlc.arg(kind)
    AND status IN ('succeeded', 'dead');

-- For the metrics. System-wide on purpose (no tenant_id), like ClaimJob: it
-- returns only totals per kind and status, never whose jobs they are. Finished
-- jobs are left out: they only pile up.
-- name: CountJobsByStatus :many
SELECT kind,
    status,
    COUNT(*) AS total
FROM jobs
WHERE status IN ('queued', 'running', 'dead')
GROUP BY kind,
    status;
