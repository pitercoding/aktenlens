# 0022. PDF text extraction: untrusted input, strict limits

Status: accepted

## Context

Every uploaded PDF is a file from the internet, and parsing it is how many
real attacks start: decompression bombs, huge pages, crafted fonts, endless
loops. The text that comes out is also untrusted: later it goes to a database
and to an LLM prompt. The extraction runs in the same process family as the API
on a 512 MB server.

## Decision

- **Use `pdftotext` (Poppler) as an external program**, called with
  `exec.CommandContext`: no shell, and the only variable argument is the path of
  a temporary file we created. A parser bug then cannot corrupt the Go process.
- **Limits, all with a test:** 30 s timeout, at most 200 pages (`-l`), input of
  at most 10 MiB (the upload limit), output of at most 4 MiB (the process is
  killed when it is reached), and a memory cap per run (`prlimit`, see ADR 0019).
- **Clean environment:** the child gets an allowlist (`PATH`, `TMPDIR`, ...),
  never the parent's `DATABASE_URL` or storage keys.
- **Temporary file removed in every case**, and checked by the tests.
- **Sanitizing the output:** valid UTF-8 (bad bytes replaced), no NUL bytes and
  no control characters except newline and tab, `CRLF` to `LF`, and at most
  1 Mi characters. The text is stored and read as data, never executed or
  interpreted.
- **Errors say what to do next:** a PDF that cannot be read (encrypted or
  damaged: `pdftotext` exit 1 or 3) is permanent, so the job does not retry. A
  timeout, a missing tool, or any other exit is a normal error and is retried.
  `ErrToolNotFound` is noticed at startup, not on the first document.
- **The text lives in its own table, `document_texts`:** one row per document,
  with `tenant_id` and a composite foreign key. Keeping a megabyte of text out of
  `documents` keeps the list query light. The upsert has a `WHERE` that stops a
  wrong tenant from overwriting another tenant's text (a bug found by a test).
- **No text in logs, errors or the audit log.** `last_error` is capped at 500
  characters and holds a reason, never content.
- **Scanned PDFs without a text layer** give an empty text and are `text_extracted`.
  OCR is out of scope.

## Alternatives considered

- **A pure Go PDF library:** reads many real PDFs worse, and a bug there runs
  inside our process with our secrets.
- **A sandbox (nsjail, gVisor, a separate container):** the right answer at
  scale, but not on one free web service. The caps above and the clean
  environment are the part that fits. The missing sandbox is a known limitation.
- **Store the text in `documents`:** simpler, but every list would load it.

## Consequences

- The image needs `poppler-utils` (ADR 0019), and Poppler must be kept up to
  date: it is the most exposed code of the system.
- The first 200 pages are read; a longer PDF is cut silently at that point.
  The cap protects the server, and the limit is a constant that is easy to
  change.
- No endpoint returns the whole extracted text. Answers to questions quote
  excerpts of it ([ADR 0029](0029-rag-answers-with-citations.md)).
