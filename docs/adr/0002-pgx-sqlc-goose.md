# 0002. Use pgx, sqlc and goose instead of an ORM

Status: accepted

## Context

The API stores all data in PostgreSQL, with pgvector for embeddings later.
Every query must filter by `tenant_id`, so we want to see and control the SQL.
We also need versioned schema migrations.

## Decision

- **pgx** (`pgxpool`) as the PostgreSQL driver and connection pool.
- **sqlc** to generate type-safe Go code from hand-written SQL queries.
- **goose** for migrations, run with `go tool goose` (pinned in `go.mod`).

## Alternatives considered

- **GORM or another ORM:** less SQL to write, but the queries are hidden,
  and a missing `tenant_id` filter is harder to spot in review.
  pgvector support is also weaker.
- **`database/sql` with plain strings:** no extra tool, but no type checking
  and a lot of repeated scanning code.
- **golang-migrate:** works well, but goose can be installed as a Go tool
  with no separate binary.

## Consequences

- SQL is written by hand, so queries are explicit and easy to review.
- sqlc fails at generation time if a query does not match the schema.
- Migrations are plain SQL files in `backend/db/migrations`.
- The team (one person) must learn SQL well, which is a goal of the project.
