-- Reprocessing a document runs the extraction again, and the new text replaces
-- the old one. Two guards against a wrong tenant_id:
--   - a new text: the foreign key (document, tenant) refuses it;
--   - an existing text: the WHERE below refuses to overwrite it. Without the
--     WHERE, the update path would skip the foreign key and a wrong tenant
--     could replace the text of another tenant.
-- Returns the rows changed: 0 means "an existing text of another tenant".
-- name: UpsertDocumentText :execrows
INSERT INTO document_texts (document_id, tenant_id, content)
VALUES (
        sqlc.arg(document_id),
        sqlc.arg(tenant_id),
        sqlc.arg(content)
    ) ON CONFLICT (document_id) DO
UPDATE
SET content = EXCLUDED.content,
    created_at = NOW()
WHERE document_texts.tenant_id = EXCLUDED.tenant_id;

-- Tenant-scoped: the text of a document of another tenant is "not found".
-- name: GetDocumentText :one
SELECT *
FROM document_texts
WHERE tenant_id = sqlc.arg(tenant_id)
    AND document_id = sqlc.arg(document_id);

-- Whether the text of a document was extracted (an empty text counts: the
-- extraction ran). It does not load the text, which can be big. Tenant-scoped.
-- name: HasDocumentText :one
SELECT EXISTS (
        SELECT 1
        FROM document_texts
        WHERE tenant_id = sqlc.arg(tenant_id)
            AND document_id = sqlc.arg(document_id)
    );
