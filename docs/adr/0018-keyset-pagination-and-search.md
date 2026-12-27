# 0018. Keyset pagination and file name search

Status: accepted

## Context

A tenant can have many documents. The list must stay fast on page 1000 and must
not skip or repeat a document when new ones arrive between two requests.

## Decision

- **Order:** newest first, by `(created_at, id)` descending. The id breaks ties
  between uploads in the same instant, so no row is lost between pages. An index
  on `(tenant_id, created_at DESC, id DESC)` serves the query.
- **Keyset, not `OFFSET`.** The next page starts after the `(created_at, id)` of
  the last row. The cursor is the base64 of a small JSON; clients treat it as
  opaque text. It is not signed: a forged cursor can only move where the list
  starts, because the tenant filter stays in the query.
- **Is there a next page?** The query asks for `limit + 1` rows. The extra row is
  never shown; it only decides whether `next_cursor` is set. No `COUNT`.
- **Limits:** `limit` is 1 to 100 (default 20, an explicit `0` is an error).
- **Filters:** `status` (one of five values from a `CHECK`) and `q` (part of the
  file name, at most 100 characters, case-insensitive). Filters by type and
  end date came with the AI analysis.
- **The search text is not a pattern.** `\`, `%` and `_` are escaped before the
  `ILIKE`, so `100%` finds `100%.pdf` and not `1000.pdf`.
- **Every parameter is validated.** A wrong `limit`, `cursor`, `status` or `q`
  answers `422` and names the parameter. A cursor longer than 512 characters is
  refused before it is decoded.
- **The answer** is `{"items": [...], "next_cursor": null | "..."}`. An empty list
  is `[]`, never `null`.

## Alternatives considered

- **`LIMIT/OFFSET`:** simple, but slow on deep pages and unstable when rows are
  added.
- **A signed or encrypted cursor:** protects nothing here, since the tenant filter
  already does.
- **Trigram index or full-text search:** worth it for large tenants, not for the
  current size.
- **A total count:** a second query for a number the interface rarely needs.

## Consequences

- `ILIKE '%text%'` cannot use a normal index. It scans only the tenant's rows,
  which is fine now; `pg_trgm` is the next step if it becomes slow.
- There is no "jump to page N", only next.
- Dates in the cursor keep microseconds, matching PostgreSQL, so the boundary
  row is never repeated.
