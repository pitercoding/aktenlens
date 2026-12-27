-- The caller generates the id, because the storage key is built from it
-- (tenant_id/id) before the row exists. The database checks that format.
-- name: CreateDocument :one
INSERT INTO documents (
        id,
        tenant_id,
        uploaded_by,
        filename,
        storage_key,
        sha256,
        size_bytes
    )
VALUES (
        sqlc.arg(id),
        sqlc.arg(tenant_id),
        sqlc.arg(uploaded_by),
        sqlc.arg(filename),
        sqlc.arg(storage_key),
        sqlc.arg(sha256),
        sqlc.arg(size_bytes)
    )
RETURNING *;

-- Tenant-scoped. How many documents the tenant keeps, for the upload limit. The
-- caller locks the tenant first (LockTenant), so the number stays true.
-- name: CountDocuments :one
SELECT count(*)
FROM documents
WHERE tenant_id = sqlc.arg(tenant_id);

-- Tenant-scoped: a document of another tenant is simply "not found".
-- name: GetDocument :one
SELECT *
FROM documents
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id);

-- Tenant-scoped. Newest first, with "keyset" pagination: the next page starts
-- after the (created_at, id) of the last row of the previous one. No OFFSET.
-- Every filter is optional: a NULL parameter means "do not filter".
-- The extraction filters need the join. It is a LEFT JOIN so that a document
-- with no extraction yet is still listed when no such filter is given; with a
-- filter, its NULL columns never match. "after" and "before" are strict.
-- name: ListDocuments :many
SELECT d.*
FROM documents d
    LEFT JOIN extractions e ON e.document_id = d.id
    AND e.tenant_id = d.tenant_id
WHERE d.tenant_id = sqlc.arg(tenant_id)
    AND (
        sqlc.narg(status)::text IS NULL
        OR d.status = sqlc.narg(status)::text
    )
    AND (
        sqlc.narg(filename_pattern)::text IS NULL
        OR d.filename ILIKE sqlc.narg(filename_pattern)::text
    )
    AND (
        sqlc.narg(doc_type)::text IS NULL
        OR e.doc_type = sqlc.narg(doc_type)::text
    )
    AND (
        sqlc.narg(expires_after)::date IS NULL
        OR e.end_date > sqlc.narg(expires_after)::date
    )
    AND (
        sqlc.narg(expires_before)::date IS NULL
        OR e.end_date < sqlc.narg(expires_before)::date
    )
    AND (
        sqlc.narg(after_created_at)::timestamptz IS NULL
        OR (d.created_at, d.id) < (
            sqlc.narg(after_created_at)::timestamptz,
            sqlc.narg(after_id)::uuid
        )
    )
ORDER BY d.created_at DESC,
    d.id DESC
LIMIT sqlc.arg(row_limit);

-- Tenant-scoped. Returns the storage key so the caller can delete the file.
-- name: DeleteDocument :one
DELETE FROM documents
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id)
RETURNING storage_key;

-- The worker moves a document forward. Tenant-scoped, and only from the right
-- status, so running the same job twice cannot move a document back. The rows
-- changed tell the caller if the step really happened (1) or not (0).
-- name: MarkDocumentTextExtracted :execrows
UPDATE documents
SET status = 'text_extracted'
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id)
    AND status = 'uploaded';

-- The job gave up for good. Any stage can fail, except one already failed.
-- name: MarkDocumentFailed :execrows
UPDATE documents
SET status = 'failed'
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id)
    AND status <> 'failed';

-- Reprocess: a failed document goes back to the start of the pipeline. Only
-- from "failed", so a document that is moving forward is never sent back.
-- Tenant-scoped.
-- name: ResetFailedDocument :execrows
UPDATE documents
SET status = 'uploaded'
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id)
    AND status = 'failed';

-- The worker moves a document from "text_extracted" to "analyzed". Like the
-- other steps: tenant-scoped, only from the right status, and the rows changed
-- say if the step really happened (1) or not (0).
-- name: MarkDocumentAnalyzed :execrows
UPDATE documents
SET status = 'analyzed'
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id)
    AND status = 'text_extracted';

-- Reprocess a document whose ANALYSIS failed: its text is already saved, so it
-- goes back to "text_extracted" and only the analysis runs again, not the PDF
-- extraction. Like ResetFailedDocument, only from "failed", so a document that is
-- moving forward is never sent back. Tenant-scoped.
-- name: ResetFailedAnalysis :execrows
UPDATE documents
SET status = 'text_extracted'
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id)
    AND status = 'failed';

-- The embeddings are saved: the document can be searched. Like the other steps:
-- tenant-scoped, only from the right status, and the rows changed say if the
-- step really happened.
-- name: MarkDocumentReady :execrows
UPDATE documents
SET status = 'ready'
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id)
    AND status = 'analyzed';

-- Reprocess a document whose EMBEDDINGS failed: its analysis is saved, so it
-- goes back to "analyzed" and only the embeddings are made again. Only from
-- "failed". Tenant-scoped.
-- name: ResetFailedEmbedding :execrows
UPDATE documents
SET status = 'analyzed'
WHERE tenant_id = sqlc.arg(tenant_id)
    AND id = sqlc.arg(id)
    AND status = 'failed';
