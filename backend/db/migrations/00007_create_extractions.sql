-- +goose Up
-- What the AI read from a document: the structured fields. They are columns
-- (not just text) so that SQL can filter and sort by them, for example "the
-- contracts that end in the next 60 days".
CREATE TABLE extractions (
    -- One extraction per document. Reprocessing replaces it.
    document_id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    doc_type TEXT NOT NULL,
    -- The names of the companies and people in the document: a JSON list of
    -- strings. The model's words, so untrusted data: stored and shown, never run.
    parties JSONB NOT NULL DEFAULT '[]',
    -- Money in cents (a whole number), never a float: 12500.00 EUR is 1250000.
    -- Amount and currency come together or not at all.
    amount_cents BIGINT,
    currency TEXT,
    start_date DATE,
    end_date DATE,
    notice_period_days INTEGER,
    -- The whole answer of the model, kept to audit and to improve the prompt.
    raw JSONB NOT NULL,
    -- Which model gave the answer (for example "gpt-4o-mini").
    model TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    -- Over (document, tenant) together, so the extraction can never be saved
    -- under another tenant. Deleting the document deletes it (DSGVO).
    CONSTRAINT extractions_document_fkey FOREIGN KEY (document_id, tenant_id)
        REFERENCES documents (id, tenant_id) ON DELETE CASCADE,
    -- The same list as the JSON Schema we send to the model.
    CONSTRAINT extractions_doc_type_valid CHECK (
        doc_type IN ('contract', 'invoice', 'employment', 'insurance', 'report', 'other')
    ),
    CONSTRAINT extractions_parties_valid CHECK (
        jsonb_typeof(parties) = 'array' AND jsonb_array_length(parties) <= 20
    ),
    CONSTRAINT extractions_amount_not_negative CHECK (amount_cents IS NULL OR amount_cents >= 0),
    CONSTRAINT extractions_currency_format CHECK (currency IS NULL OR currency ~ '^[A-Z]{3}$'),
    CONSTRAINT extractions_amount_has_currency CHECK ((amount_cents IS NULL) = (currency IS NULL)),
    -- With a NULL date the comparison is NULL, and a CHECK accepts NULL.
    CONSTRAINT extractions_dates_in_order CHECK (end_date >= start_date),
    CONSTRAINT extractions_notice_not_negative CHECK (notice_period_days IS NULL OR notice_period_days >= 0),
    CONSTRAINT extractions_raw_valid CHECK (
        jsonb_typeof(raw) = 'object' AND octet_length(raw::text) <= 65536
    ),
    CONSTRAINT extractions_model_length CHECK (char_length(model) BETWEEN 1 AND 100)
);

-- For the questions of phase 5 ("what ends before this date?"), one tenant at a time.
CREATE INDEX extractions_tenant_end_date_idx ON extractions (tenant_id, end_date)
    WHERE end_date IS NOT NULL;

-- +goose Down
DROP TABLE IF EXISTS extractions;
