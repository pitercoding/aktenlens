-- Saving again replaces the extraction (reprocessing). Two guards against a
-- wrong tenant_id, the same as UpsertDocumentText:
--   - a new row: the foreign key (document, tenant) refuses it;
--   - an existing row: the WHERE below refuses to overwrite it. Without the
--     WHERE, the update path would skip the foreign key and a wrong tenant
--     could replace the extraction of another tenant.
-- Returns the rows changed: 0 means "an existing extraction of another tenant".
-- name: UpsertExtraction :execrows
INSERT INTO extractions (
        document_id,
        tenant_id,
        doc_type,
        parties,
        amount_cents,
        currency,
        start_date,
        end_date,
        notice_period_days,
        raw,
        model
    )
VALUES (
        sqlc.arg(document_id),
        sqlc.arg(tenant_id),
        sqlc.arg(doc_type),
        sqlc.arg(parties),
        sqlc.narg(amount_cents),
        sqlc.narg(currency),
        sqlc.narg(start_date),
        sqlc.narg(end_date),
        sqlc.narg(notice_period_days),
        sqlc.arg(raw),
        sqlc.arg(model)
    ) ON CONFLICT (document_id) DO
UPDATE
SET doc_type = EXCLUDED.doc_type,
    parties = EXCLUDED.parties,
    amount_cents = EXCLUDED.amount_cents,
    currency = EXCLUDED.currency,
    start_date = EXCLUDED.start_date,
    end_date = EXCLUDED.end_date,
    notice_period_days = EXCLUDED.notice_period_days,
    raw = EXCLUDED.raw,
    model = EXCLUDED.model,
    created_at = NOW()
WHERE extractions.tenant_id = EXCLUDED.tenant_id;

-- Tenant-scoped: the extraction of a document of another tenant is "not found".
-- name: GetExtraction :one
SELECT *
FROM extractions
WHERE tenant_id = sqlc.arg(tenant_id)
    AND document_id = sqlc.arg(document_id);
