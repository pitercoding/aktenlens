-- +goose Up
-- The text of a document cut into pieces, each with its embedding: a list of
-- numbers that stands for its meaning. The search compares the embedding of the
-- question with these.
CREATE TABLE chunks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    document_id UUID NOT NULL,
    -- The place of the piece in the document, from 0.
    position INTEGER NOT NULL,
    -- Untrusted text from the document: stored and shown, never run.
    content TEXT NOT NULL,
    -- 1536 is the size of the OpenAI "text-embedding-3-small" vectors. A model
    -- with another size needs a new migration and new embeddings.
    embedding vector(1536) NOT NULL,
    -- Vectors of different models cannot be compared, so the search needs it.
    model TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    -- Over (document, tenant) together, so a chunk can never be saved under
    -- another tenant. Deleting the document deletes it (DSGVO).
    CONSTRAINT chunks_document_fkey FOREIGN KEY (document_id, tenant_id)
        REFERENCES documents (id, tenant_id) ON DELETE CASCADE,
    CONSTRAINT chunks_position_key UNIQUE (document_id, position),
    CONSTRAINT chunks_position_not_negative CHECK (position >= 0),
    -- extract.ChunkSize is 1500; this is the second barrier.
    CONSTRAINT chunks_content_length CHECK (char_length(content) BETWEEN 1 AND 2000),
    CONSTRAINT chunks_model_length CHECK (char_length(model) BETWEEN 1 AND 100)
);

-- The search looks at all the chunks of ONE tenant and sorts them by distance
-- (an exact search). There is no approximate vector index on purpose: with the
-- tenant filter it could miss results, and the data is small.
CREATE INDEX chunks_tenant_idx ON chunks (tenant_id);

-- A new kind of job: make the embeddings of a document.
ALTER TABLE jobs DROP CONSTRAINT jobs_kind_valid;
ALTER TABLE jobs ADD CONSTRAINT jobs_kind_valid CHECK (kind IN ('extract_text', 'analyze', 'embed'));

-- +goose Down
DELETE FROM jobs WHERE kind = 'embed';
ALTER TABLE jobs DROP CONSTRAINT jobs_kind_valid;
ALTER TABLE jobs ADD CONSTRAINT jobs_kind_valid CHECK (kind IN ('extract_text', 'analyze'));
DROP TABLE IF EXISTS chunks;
