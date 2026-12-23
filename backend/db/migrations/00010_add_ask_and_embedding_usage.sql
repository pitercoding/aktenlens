-- +goose Up
-- Questions have their own daily counter, so asking never stops uploads from
-- being processed. Embeddings have no counter, only tokens (the cost).
ALTER TABLE llm_usage
    ADD COLUMN ask_calls INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN embedding_tokens BIGINT NOT NULL DEFAULT 0,
    ADD CONSTRAINT llm_usage_ask_not_negative CHECK (ask_calls >= 0),
    ADD CONSTRAINT llm_usage_embedding_not_negative CHECK (embedding_tokens >= 0);

-- +goose Down
ALTER TABLE llm_usage
    DROP COLUMN ask_calls,
    DROP COLUMN embedding_tokens;
