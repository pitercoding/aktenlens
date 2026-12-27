# 0024. OpenAI Structured Outputs behind an Extractor interface

Status: accepted

## Context

Phase 4 turns the text of a document into fields (type, parties, amount, dates)
that SQL can filter. A language model does it. The provider can change, tests
must never call a real provider, and the text of a document is untrusted
(ADR 0025).

## Decision

- **An interface, `analyze.Extractor`:** `Extract(ctx, text) (Output, error)`. The
  `Output` holds the checked result, the raw answer, the usage in tokens and the
  name of the model. Two implementations: `OpenAI` and `Fake` (a golden file in
  `testdata/`). No test of the project calls a real provider.
- **OpenAI chat completions with Structured Outputs** (`response_format:
  json_schema`, `strict: true`). The model is asked for a JSON that follows our
  schema, and the answer is checked again by us (ADR 0025).
- **`net/http` only, no SDK.** No new dependency, every byte of the request is
  visible, and the tests use `httptest.Server`.
- **The request limits cost and exposure:** `max_completion_tokens` caps the
  answer (and its cost), `store: false` asks the provider not to keep the
  document, and the text sent is cut to `LLM_MAX_INPUT_CHARS`.
- **Failures of the provider are three errors**, because the worker acts
  differently on each: `ErrUnavailable` (429, 5xx, timeout, network: try again
  later), `ErrConfig` (401, 403, 404: a problem of key, model or address, to be
  fixed by whoever runs the system) and `ErrRejected` (400, 413, 422: the same
  request will be refused again). A refused, cut or invalid answer is
  `ErrInvalidResult`. Errors hold only a fixed message and a status: never the
  key, the document or what the provider wrote.
- **Safe transport:** the base URL must be `https` (`http` only for localhost),
  redirects are never followed (the key and the document could go to another
  host), and at most 1 MiB of the answer is read.
- **The model name is required** (`OPENAI_MODEL`), with no default: model names
  change, and a stale default would fail in production.
- **The default provider is `fake`.** With no settings the system works, with no
  key and no cost.

## Alternatives considered

- **The official SDK:** less code, but a big new dependency and a hidden request.
- **Claude API:** a good option behind the same interface. OpenAI was chosen for
  Structured Outputs with a strict JSON Schema.
- **Only the Fake in this phase:** zero cost, but no real AI in production.

## Consequences

- **Privacy (DSGVO):** the text of the document leaves our servers for the
  provider. The public demo uses fictional documents only, and the README must
  say so. Logs never hold document text or the key.
- A model that "thinks" before answering can use its token cap on reasoning and
  answer `finish_reason=length`, which is refused. Use a small model without
  that behavior, or raise the cap.
- Swapping the provider means one new type that implements `Extractor`.
