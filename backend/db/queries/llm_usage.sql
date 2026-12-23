-- Reserve one AI call for the tenant on this day, if the daily limit allows.
-- It is ONE statement, so the database decides who gets the last place when
-- many workers ask at the same time: no "read the counter, then write it" race.
--   - no row yet: the INSERT creates it with 1 call (the SELECT ... WHERE makes
--     a limit of 0 refuse even the first call);
--   - row exists: the UPDATE adds 1, but only while calls < limit.
-- Returns the rows changed: 1 = reserved, 0 = the limit was reached.
-- name: ReserveLLMCall :execrows
INSERT INTO llm_usage (tenant_id, day, calls)
SELECT sqlc.arg(tenant_id),
    sqlc.arg(day)::date,
    1
WHERE sqlc.arg(call_limit)::int > 0 ON CONFLICT (tenant_id, day) DO
UPDATE
SET calls = llm_usage.calls + 1
WHERE llm_usage.calls < sqlc.arg(call_limit)::int;

-- After the call, add the tokens the provider reported. Only to a day that
-- already has a reservation. Tenant-scoped. Returns the rows changed.
-- name: AddLLMTokens :execrows
UPDATE llm_usage
SET input_tokens = input_tokens + sqlc.arg(input_tokens)::bigint,
    output_tokens = output_tokens + sqlc.arg(output_tokens)::bigint
WHERE tenant_id = sqlc.arg(tenant_id)
    AND day = sqlc.arg(day)::date;

-- Tenant-scoped.
-- name: GetLLMUsage :one
SELECT *
FROM llm_usage
WHERE tenant_id = sqlc.arg(tenant_id)
    AND day = sqlc.arg(day)::date;

-- Give a reserved place back, for a call that never reached the provider
-- (it was down), so that an outage does not eat the daily budget of a tenant.
-- Never goes below zero. Tenant-scoped. Returns the rows changed.
-- name: ReleaseLLMCall :execrows
UPDATE llm_usage
SET calls = GREATEST(calls - 1, 0)
WHERE tenant_id = sqlc.arg(tenant_id)
    AND day = sqlc.arg(day)::date;

-- Like ReserveLLMCall, but for questions, which have their own counter and
-- limit. Returns the rows changed: 1 = reserved, 0 = the limit was reached.
-- name: ReserveAskCall :execrows
INSERT INTO llm_usage (tenant_id, day, ask_calls)
SELECT sqlc.arg(tenant_id),
    sqlc.arg(day)::date,
    1
WHERE sqlc.arg(call_limit)::int > 0 ON CONFLICT (tenant_id, day) DO
UPDATE
SET ask_calls = llm_usage.ask_calls + 1
WHERE llm_usage.ask_calls < sqlc.arg(call_limit)::int;

-- Like ReleaseLLMCall, for a question that never reached the provider.
-- name: ReleaseAskCall :execrows
UPDATE llm_usage
SET ask_calls = GREATEST(ask_calls - 1, 0)
WHERE tenant_id = sqlc.arg(tenant_id)
    AND day = sqlc.arg(day)::date;

-- Embeddings are counted only in tokens. No call was reserved before, so the
-- row of the day may not exist yet.
-- name: AddEmbeddingTokens :exec
INSERT INTO llm_usage (tenant_id, day, embedding_tokens)
VALUES (
        sqlc.arg(tenant_id),
        sqlc.arg(day)::date,
        sqlc.arg(tokens)::bigint
    ) ON CONFLICT (tenant_id, day) DO
UPDATE
SET embedding_tokens = llm_usage.embedding_tokens + EXCLUDED.embedding_tokens;
