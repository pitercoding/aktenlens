-- +goose Up
-- Lets other tables point to "this document of this tenant" with one foreign
-- key over both columns. A job (or a text) can then never belong to a document
-- of another tenant, even if the code has a bug. The id is already unique, so
-- this adds no real restriction: it only gives the foreign key something to
-- point to.
ALTER TABLE documents
ADD CONSTRAINT documents_id_tenant_key UNIQUE (id, tenant_id);

-- The work queue. The workers read this table; there is no other broker.
-- A worker takes a job with "SELECT ... FOR UPDATE SKIP LOCKED", so two workers
-- never take the same one.
CREATE TABLE jobs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    document_id UUID NOT NULL,
    -- What to do. All the kinds of the pipeline (phases 3 and 4), so no
    -- migration is needed when the analysis arrives.
    kind TEXT NOT NULL,
    -- queued: waiting for a worker (or for run_after).
    -- running: a worker has it (locked_at says since when).
    -- succeeded: done.
    -- dead: gave up (too many attempts or an error that retrying cannot fix).
    -- A failed attempt that will be retried goes back to "queued".
    status TEXT NOT NULL DEFAULT 'queued',
    -- Counts the attempts already started. max_attempts is the limit.
    attempts INT NOT NULL DEFAULT 0,
    max_attempts INT NOT NULL DEFAULT 5,
    -- Not before this moment. A retry sets it in the future (the backoff).
    run_after TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- When a worker took the job. Only set while running. If a worker dies, an
    -- old locked_at is how we know the job is stuck.
    locked_at TIMESTAMPTZ,
    -- A short reason for the last failure. Never document content.
    last_error TEXT,
    -- The same key never creates a second job (for example,
    -- "extract_text:<document id>"). The database decides, so two simultaneous
    -- requests cannot both win.
    idempotency_key TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    -- Over (document, tenant) together: see the constraint above. Deleting the
    -- document deletes its jobs (the right to erasure, DSGVO).
    CONSTRAINT jobs_document_fkey FOREIGN KEY (document_id, tenant_id)
        REFERENCES documents (id, tenant_id) ON DELETE CASCADE,
    CONSTRAINT jobs_kind_valid CHECK (kind IN ('extract_text', 'analyze')),
    CONSTRAINT jobs_status_valid CHECK (
        status IN ('queued', 'running', 'succeeded', 'dead')
    ),
    CONSTRAINT jobs_attempts_valid CHECK (attempts >= 0),
    CONSTRAINT jobs_max_attempts_valid CHECK (max_attempts >= 1),
    -- A job is locked exactly while it is running.
    CONSTRAINT jobs_lock_matches_status CHECK (
        (status = 'running') = (locked_at IS NOT NULL)
    ),
    CONSTRAINT jobs_last_error_length CHECK (char_length(last_error) <= 500),
    CONSTRAINT jobs_idempotency_key_length CHECK (
        char_length(idempotency_key) BETWEEN 1 AND 200
    ),
    CONSTRAINT jobs_idempotency_key_key UNIQUE (idempotency_key)
);

-- Serves "the next job to run": only the queued ones are in this index, so it
-- stays small however many finished jobs the table has.
CREATE INDEX jobs_queued_idx ON jobs (run_after, created_at)
WHERE status = 'queued';

-- Serves the search for stuck jobs (a worker that died while running).
CREATE INDEX jobs_running_idx ON jobs (locked_at)
WHERE status = 'running';

-- Serves "the jobs of this document" (and the delete cascade).
CREATE INDEX jobs_document_idx ON jobs (document_id);

-- +goose Down
DROP TABLE IF EXISTS jobs;
ALTER TABLE documents DROP CONSTRAINT IF EXISTS documents_id_tenant_key;
