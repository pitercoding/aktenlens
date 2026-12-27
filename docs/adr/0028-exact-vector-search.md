# 0028. The vector search is exact, without an approximate index

Status: accepted

## Context

pgvector can compare a question with every vector (exact), or use an index such
as HNSW that looks at only some of them (approximate). Every search here is
limited to one tenant.

## Decision

- **Exact search:** `WHERE tenant_id = ...` (B-tree index), sorted by cosine
  distance (`<=>`), at most 8 chunks. Only `ready` documents and vectors of the
  current model.
- **No HNSW index for now.**

## Alternatives considered

- **HNSW:** fast with many vectors, but it picks its candidates before the
  tenant filter is applied, so a small tenant can get few or no results although
  it has matches. It also costs memory on a free database.
- **One index or partition per tenant:** solves the filter, but is much more to
  operate.

## Consequences

- No result is ever missed, and the tenant filter is plain SQL that the tests
  check.
- The time grows with the number of chunks of one tenant. Revisit when a tenant
  has tens of thousands of chunks or the search gets slow.
