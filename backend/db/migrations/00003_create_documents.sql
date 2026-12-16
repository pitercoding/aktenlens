-- +goose Up
CREATE TABLE documents (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    -- No ON DELETE rule on purpose: there is no "delete account" feature yet, and
    -- the database must not silently orphan documents. Decide when it exists.
    uploaded_by UUID NOT NULL REFERENCES users (id),
    -- Only metadata. It is never used to build a file path.
    filename TEXT NOT NULL,
    storage_key TEXT NOT NULL,
    -- SHA-256 of the file content (32 bytes), used to refuse duplicates.
    sha256 BYTEA NOT NULL,
    size_bytes BIGINT NOT NULL,
    status TEXT NOT NULL DEFAULT 'uploaded',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    CONSTRAINT documents_filename_length CHECK (
        char_length(filename) BETWEEN 1 AND 255
    ),
    CONSTRAINT documents_sha256_length CHECK (octet_length(sha256) = 32),
    CONSTRAINT documents_size_positive CHECK (size_bytes > 0),
    -- All the statuses of the pipeline (phases 2 to 4), so no migration is
    -- needed when the worker starts changing them.
    CONSTRAINT documents_status_valid CHECK (
        status IN (
            'uploaded',
            'text_extracted',
            'analyzed',
            'ready',
            'failed'
        )
    ),
    -- The key is always "<tenant id>/<document id>": two UUIDs we generate.
    -- This makes path traversal and a key in another tenant's folder impossible.
    CONSTRAINT documents_storage_key_format CHECK (storage_key = tenant_id::text || '/' || id::text),
    -- The same file (same content) cannot be uploaded twice in one tenant.
    -- Another tenant may upload it. The database decides, so two simultaneous
    -- uploads cannot both succeed.
    CONSTRAINT documents_tenant_sha256_key UNIQUE (tenant_id, sha256)
);

-- Serves the document list: newest first, one tenant at a time, with a stable
-- order for cursor pagination (created_at, then id to break ties).
CREATE INDEX documents_tenant_created_idx ON documents (tenant_id, created_at DESC, id DESC);

-- +goose Down
DROP TABLE IF EXISTS documents;
