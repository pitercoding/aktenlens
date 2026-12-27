# 0020. Reprocess restarts the job row of the document

Status: accepted

## Context

A document can get stuck: the worker gives up (`failed`, job `dead`), or the
stale-job reaper kills a job after repeated crashes, or the document is older
than the queue and has no job at all. An admin needs a way to try again.

The job has an idempotency key `extract_text:<document id>` that is unique, so a
"new" job for the same work is refused by design (ADR 0021). Something has to
give: the key, or the idea of a second row.

There was also an open question: when the reaper kills a job, the
document should become `failed`. A rule like "document `uploaded` and a `dead`
job means failed" is wrong if a document can have an old dead job and a new
queued one.

## Decision

- **`POST /api/v1/documents/{id}/reprocess`**, for `admin` and `owner` only.
  It answers `202 Accepted` with the document, like the upload: the work is done
  later by the worker.
- **The job row is restarted, not copied.** One query (`RequeueJob`) sets a
  `succeeded` or `dead` job back to `queued` with `attempts = 0`, no error and
  `run_after = NOW()`. A document therefore has exactly one job per kind, the
  key never changes, and "the job of this document is dead" always means this
  document.
- **A job that is `queued` or `running` is never touched.** The same query
  changes 0 rows, and the answer is `409` ("already being processed").
- **No job yet** (a document from before the queue): the job is created with the
  normal `Enqueue`. Only if neither works, the answer is `409`.
- **Which documents:** `failed`, `uploaded` or `text_extracted` (stuck without a
  live job), and since Phase 5 also `analyzed`. `ready` answers `409` ("cannot be
  reprocessed"): it is done, and a finished result (which cost money) must not
  be thrown away.
  *Phase 4 change:* `text_extracted` used to answer `409`. Now it is stuck-able,
  because the analysis is a step that can be given up on (the reaper) and
  because documents from before the analysis have no `analyze` job.
- **The job that restarts depends on the step that is broken (Phase 4).** A
  document has one job per kind (`extract_text`, `analyze`), and the rule is:
  `uploaded` restarts `extract_text`; `text_extracted` restarts `analyze`;
  `failed` restarts `analyze` if its text is already saved (`HasDocumentText`),
  and `extract_text` if not. The status decides, not the presence of text: an
  `uploaded` document with a text still restarts the extraction, because the
  analysis cannot run before the status is `text_extracted`.
- **A failed document goes back to the step of that job**, in the same
  transaction: to `uploaded` (`ResetFailedDocument`) when the extraction
  restarts, and to `text_extracted` (`ResetFailedAnalysis`) when the analysis
  restarts. Both are only from `failed`. This way the PDF is not read again when
  only the AI failed, and a bad AI answer or the daily limit is fixed by one
  click the next day.
- **Everything in one transaction** with an audit entry `document.reprocess`
  (with the user). Two simultaneous requests are safe: the second waits for the
  row lock of the first, finds the job queued and answers `409`. A test runs
  eight at once and expects exactly one winner and one audit entry.
- **Phase 5 change:** there is a third job, `embed`. `analyzed` restarts it
  (this also covers documents from before the search). A `failed` document with
  an extraction restarts only `embed` and goes back to `analyzed`
  (`ResetFailedEmbedding`); the analysis is not paid for again.
- **Errors, in order:** unknown role `403`; document not in the caller's tenant
  `404` (same body as an unknown id, ADR 0017); role below admin `403`; not in a
  state that can be reprocessed `409`; already queued or running `409`.
- **The reaper does not mark the document `failed`.** A job that the reaper
  kills leaves the document in its status (`uploaded` or `text_extracted`) with
  a `dead` job. This needs three
  worker crashes on the same job, so it is very rare, and the document is not
  lost: reprocess accepts `uploaded` and `text_extracted` and restarts that dead job. Marking it
  `failed` would need its own audit entry and a query that crosses two tables
  in the housekeeping job, for little gain. Revisit if it ever shows up in
  practice.

## Alternatives considered

- **A new job with a new key (`extract_text:<id>:<n>`):** keeps the history of
  runs, but there are then several jobs per document, and every "is it dead?"
  question needs "the newest one". More rows and more ways to be wrong.
- **Delete the old job and enqueue again:** two statements that can race, and
  the history is lost anyway.
- **Let a `member` reprocess their own upload:** nothing needs it,
  and each run costs CPU on a free-tier server. Easy to open later.
- **Any status can be reprocessed:** would let a user throw away a finished
  analysis and its cost (Phase 4). `ready` stays at `409`; `analyzed` only
  continues to the next step (Phase 5).
- **Always restart from the PDF:** simpler (one job), but a bad AI answer would
  read the PDF again for nothing, and an old document with its text saved would
  repeat work.

## Consequences

- The history of earlier attempts is not kept in `jobs`. The audit log records
  that a reprocess happened, who asked, and when. `last_error` is cleared.
- Restarting resets `attempts`, so a document that always fails gets five new
  tries per reprocess. Admins only, so abuse is limited.
- A reprocessed document shows `uploaded` while it waits, with no sign that it
  is a second run. The frontend can use the audit log later if it needs one.
