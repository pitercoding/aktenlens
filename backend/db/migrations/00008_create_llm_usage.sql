-- +goose Up
-- How much AI each tenant used each day. The worker reads it before calling the
-- model, so one tenant cannot spend the whole budget.
CREATE TABLE llm_usage (
    tenant_id UUID NOT NULL REFERENCES tenants (id) ON DELETE CASCADE,
    -- The UTC day. The caller chooses it (not the database), so tests can control it.
    day DATE NOT NULL,
    -- Calls reserved (counted before the call, so a failed call also counts).
    calls INTEGER NOT NULL DEFAULT 0,
    input_tokens BIGINT NOT NULL DEFAULT 0,
    output_tokens BIGINT NOT NULL DEFAULT 0,

    PRIMARY KEY (tenant_id, day),
    CONSTRAINT llm_usage_calls_not_negative CHECK (calls >= 0),
    CONSTRAINT llm_usage_input_not_negative CHECK (input_tokens >= 0),
    CONSTRAINT llm_usage_output_not_negative CHECK (output_tokens >= 0)
);

-- +goose Down
DROP TABLE IF EXISTS llm_usage;
