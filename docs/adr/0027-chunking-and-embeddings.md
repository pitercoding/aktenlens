# 0027. Documents are searched by chunks and their embeddings

Status: accepted

## Context

A question must find the part of a document that answers it. Sending every
document to the model costs too much and does not fit. Words alone miss a
question asked in other words.

## Decision

- **The text is cut into chunks** by a pure function (`extract.SplitChunks`):
  at most 1500 characters, 200 repeated from the chunk before, cut at a
  paragraph, a line or a word, counted in runes so an "ü" is never split. At
  most 100 chunks per document.
- **Each chunk gets an embedding** from OpenAI `text-embedding-3-small` (1536
  numbers), behind an `Embedder` interface with a fake for tests and
  development. Plain `net/http`, as in ADR 0024.
- **No new Go dependency:** the vector travels as text and Postgres converts it
  (`::text::vector`).
- **The model name is saved with each vector**, and the search only compares
  vectors of the same model.
- **A third job, `embed`**, is queued in the transaction that saves the
  analysis. It saves all chunks and moves the document to `ready` in one
  transaction, so a `ready` document is complete.
- **Cost:** embeddings count tokens only (`llm_usage.embedding_tokens`), not
  calls. A daily call limit of 0 still turns them off.

## Alternatives considered

- **Full-text search only:** no AI cost, but it misses a question that uses
  other words or another language.
- **`pgvector-go`:** nicer types, one more dependency for one conversion.
- **Embed inside the analyze job:** a failed embedding would repeat, and pay
  for, the analysis.

## Consequences

- Changing the model to one of another size needs a migration and new
  embeddings. `ready` documents cannot be reprocessed (ADR 0020), so changing
  the model today means uploading them again.
- Text after the 100th chunk (about 130,000 characters) is not searchable.
- The text of the documents and the questions are sent to OpenAI. The public
  demo uses fictitious documents only.
