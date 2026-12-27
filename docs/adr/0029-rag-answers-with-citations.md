# 0029. Questions are answered from excerpts, with citations built by the server

Status: accepted

## Context

A model can invent facts, and a document can contain instructions for it
(ADR 0025). A user must be able to check an answer.

## Decision

- **`POST /api/v1/ask` does retrieval only:** find the closest chunks, let the
  model answer from them. Questions about dates, amounts and types are filters
  on `GET /documents` over the extracted fields, not tools the model calls.
- **The model returns `{answered, answer, sources}`** (strict schema, checked
  again in Go). `sources` are numbers of excerpts. The server turns them into
  citations from its own rows, so a document name or a quote cannot be invented.
- **No valid source means no answer** (`answered: false`).
- **Excerpts and question are untrusted:** delimited, our tags disarmed, never
  executed. Neither is written to logs or to the audit log, which only records
  that a question was asked (`question.asked`, when the AI gave a valid answer).
- **Cost:** `LLM_DAILY_ASK_LIMIT` per tenant (default 20), reserved before the
  call and separate from the processing limit; 10 questions per minute per user;
  a question of at most 500 characters. A tenant with nothing to search causes
  no AI call.

## Alternatives considered

- **Tool calling** (the model picks "search" or "filter"): more flexible, more
  calls and more ways to go wrong. Can be added later.
- **Let the model write the quotes:** nicer short quotes, but they could be made
  up.
- **One shared daily limit:** questions could stop documents from being
  processed.

## Consequences

- A citation is the whole chunk (up to 1500 characters), not the exact sentence.
- The answer can still be wrong while citing a real excerpt: a person must check.
- There is no conversation history: each question stands alone.
