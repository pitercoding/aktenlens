-- Tenant-scoped. Removes the chunks of one document, before saving new ones.
-- name: DeleteChunks :execrows
DELETE FROM chunks
WHERE tenant_id = sqlc.arg(tenant_id)
    AND document_id = sqlc.arg(document_id);

-- The embedding travels as text ("[0.1,0.2,...]") and Postgres turns it into a
-- vector, so no extra Go library is needed (see store.VectorLiteral).
-- name: InsertChunk :exec
INSERT INTO chunks (tenant_id, document_id, position, content, embedding, model)
VALUES (
        sqlc.arg(tenant_id),
        sqlc.arg(document_id),
        sqlc.arg(position),
        sqlc.arg(content),
        sqlc.arg(embedding)::text::vector,
        sqlc.arg(model)
    );

-- The chunks closest to a question, nearest first. "<=>" is the cosine distance
-- of pgvector: 0 means the same direction. Tenant-scoped (the most important
-- line), only documents that finished, and only vectors of the same model.
-- name: SearchChunks :many
SELECT c.document_id,
    d.filename,
    c.position,
    c.content,
    (c.embedding <=> sqlc.arg(embedding)::text::vector)::float8 AS distance
FROM chunks c
    JOIN documents d ON d.id = c.document_id
    AND d.tenant_id = c.tenant_id
WHERE c.tenant_id = sqlc.arg(tenant_id)
    AND d.status = 'ready'
    AND c.model = sqlc.arg(model)
ORDER BY distance,
    c.document_id,
    c.position
LIMIT sqlc.arg(row_limit);

-- Tells if a question can find anything, before any money is spent on it.
-- name: HasSearchableChunks :one
SELECT EXISTS (
        SELECT 1
        FROM chunks c
            JOIN documents d ON d.id = c.document_id
            AND d.tenant_id = c.tenant_id
        WHERE c.tenant_id = sqlc.arg(tenant_id)
            AND d.status = 'ready'
            AND c.model = sqlc.arg(model)
    );
