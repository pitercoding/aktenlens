# 0026. A daily AI budget per tenant, counted in the database

Status: accepted

## Context

Every AI call costs money, and registration is open. One tenant, a bug or an
attacker who uploads many files must not be able to spend the whole bill.

## Decision

- **A limit of calls per tenant per UTC day** (`LLM_DAILY_CALL_LIMIT`, default
  20, `0` turns the AI off). The numbers live in the table `llm_usage`
  (tenant, day, calls, tokens), not in memory, so the limit holds with many
  workers, many processes and after a restart.
- **A place is reserved BEFORE the call**, in one SQL statement (insert, or
  update only while `calls < limit`). Counting after the call would let many
  workers all see "there is room". A test runs 40 goroutines for 5 places and
  expects exactly 5.
- **The tokens are added after the call**, to the day of the reservation, even
  if the call ends after midnight.
- **A place is given back only when the call cost nothing:** the provider was
  unavailable or refused our key. Otherwise one outage would use a whole day in
  a few retries. A refused or bad answer, and an unknown error, keep the place:
  better to count one call too many than to pay for one that was not counted.
- **A tenant over its limit fails that document for good** (`failed`, with the
  reason), and an admin reprocesses it tomorrow. Retrying today is useless.
- **The same document is never paid twice:** a repeated job does nothing for an
  `analyzed` document, and an existing extraction is reused with no call. There
  is **no cache across tenants**: it would reveal that a file exists in another
  tenant (and copy its data).
- **Other limits on the cost of one call:** the text sent is cut
  (`LLM_MAX_INPUT_CHARS`), the answer is capped, one call has a timeout, and the
  upload is at most 10 MiB.

## Alternatives considered

- **Only a limit from an environment variable, counted from `extractions`:**
  simpler, but it does not count tokens, and a failed call would not count.
- **A counter in memory:** wrong with two processes and lost on restart.
- **Read the counter, then write it:** a race. The database decides.

## Consequences

- **The limit is per tenant, not global.** Many accounts mean many limits. The
  real ceiling is the **monthly spend limit in the OpenAI dashboard**, which is
  a required step before the key goes to production.
- The tokens of a refused answer are not counted (only the call), because the
  extractor returns no usage on an error. Revisit if the difference matters.
- The day is UTC, so the reset is at 01:00 or 02:00 in Germany.

## Phase 5 addition

Questions have their own counter (`llm_usage.ask_calls`, limit
`LLM_DAILY_ASK_LIMIT`, default 20), so asking never stops documents from being
processed. Embeddings count tokens only. `LLM_DAILY_CALL_LIMIT=0` still turns
all AI off (ADR 0029).
