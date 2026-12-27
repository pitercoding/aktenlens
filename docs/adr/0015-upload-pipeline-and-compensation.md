# 0015. Upload pipeline: spool, store, then save the row

Status: accepted

## Context

A PDF of up to 10 MiB arrives from a user. It is untrusted input: its name, its
declared type and its size cannot be believed. The free host has 512 MB of
memory. The file store (disk or R2) and PostgreSQL are two systems, so one
transaction cannot cover both.

## Decision

- **Stream, never buffer.** The handler reads the body with
  `r.MultipartReader()` (not `ParseMultipartForm`) and uses only the first part
  named `file`. Other fields are ignored.
- **Spool first.** `Spool` copies the file to a temporary file while it hashes
  it (SHA-256) and counts it. It refuses, before anything is stored: an empty
  file, a file that does not start with `%PDF-` (the content is checked, not the
  name or the `Content-Type`), and a file over 10 MiB. Nothing invalid reaches
  the storage.
- **Then store, then save.** The service generates the document id, writes the
  file to the storage under `<tenant_id>/<document_id>`, then inserts the row
  and the audit entry in one database transaction.
- **Compensation.** If the transaction fails (including a duplicate), the file
  is deleted again, with a context that ignores the request cancellation and has
  its own timeout.
- **Duplicates.** A unique index on `(tenant_id, sha256)` makes the same bytes in
  the same tenant a `409`. After the first copy is deleted, the file is accepted
  again.
- **Answer `202 Accepted`.** The document is saved with status `uploaded`; later
  phases process it.
- **Deadlines per request.** The server has short timeouts (15 s to read). The
  upload handler extends the read and write deadlines for itself with
  `http.ResponseController` (2 minutes), so slow connections can finish.
- **The file name is only metadata.** It is cleaned (no folders, no control
  characters, at most 255 characters), shown back to the user, and never used in
  a storage path, a log or the audit log.
- **The storage key is not stored by the client.** A `CHECK` in the migration
  makes `storage_key = tenant_id || '/' || id`, and the API never shows it.

## Alternatives considered

- **`ParseMultipartForm`:** simpler, but it spills to memory or to temp files in
  ways we do not control, and it parses everything before we can refuse.
- **Trust the `Content-Type` or the file extension:** both are chosen by the
  attacker.
- **Row first, then the file:** if the second step fails there is a document
  with no file, a broken document the user can see. The chosen order can only
  leave a file with no row, which is invisible and harmless.
- **Outbox or a cleanup job for orphans:** more machinery than a crash between
  two steps deserves at this size.

## Consequences

- A crash between the two steps leaves an orphan file under a random key. It is
  harmless and can be listed and removed later.
- There is no virus scan: a known limitation. The page limit is applied by the
  worker ([ADR 0022](0022-pdf-text-extraction.md)).
- The 10 MiB limit is a constant, not a setting (`MAX_UPLOAD_BYTES` was dropped on
  purpose).
- "Same file" means the same bytes. A PDF changed by one byte is a new document.
