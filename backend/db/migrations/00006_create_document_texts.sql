-- +goose Up
-- The text extracted from a document. It lives in its own table so that
-- "SELECT * FROM documents" never loads big texts by accident.
CREATE TABLE document_texts (
    -- One text per document. Reprocessing replaces it.
    document_id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    -- Untrusted data: it comes from a file anyone could have made. It is only
    -- stored and read, never executed. Empty is valid (a scanned PDF has no text).
    content TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    -- Over (document, tenant) together, so the text can never be saved under
    -- another tenant. Deleting the document deletes the text (DSGVO).
    CONSTRAINT document_texts_document_fkey FOREIGN KEY (document_id, tenant_id)
        REFERENCES documents (id, tenant_id) ON DELETE CASCADE,
    -- A safety net. The worker cuts the text before this limit.
    CONSTRAINT document_texts_content_length CHECK (char_length(content) <= 1048576)
);

-- +goose Down
DROP TABLE IF EXISTS document_texts;
