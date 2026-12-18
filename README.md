# Aktenlens

[![ci-backend](https://github.com/pitercoding/aktenlens/actions/workflows/ci-backend.yml/badge.svg)](https://github.com/pitercoding/aktenlens/actions/workflows/ci-backend.yml)

Aktenlens is a multi-tenant AI document intelligence platform.
It is in development: the account system and the document storage work and run in production. The AI features (text extraction, search, questions) come next.

## What works today

- **Accounts and tenants.** Sign up creates a company (a tenant) and its owner. Sign in uses a server-side session in an `HttpOnly` cookie. Passwords are hashed with argon2id. Roles are `owner`, `admin` and `member`. Every query is filtered by tenant, rate limits protect sign up and sign in, and cross-site writes are blocked (CSRF).
- **Documents (PDF).** Upload one PDF (up to 10 MiB, checked by content), read it, list the tenant's documents with cursor pagination and filters, get a short-lived download link, and delete. A member deletes their own uploads; an admin or the owner deletes any. The same file cannot be uploaded twice in one tenant. Uploads and deletes are written to an audit log (ids only).
- **File storage.** A small `Storage` interface with three implementations that pass the same contract tests: in memory (tests), a local folder (development) and Cloudflare R2 (production).
- **Operations.** Health endpoints, an HTTP server with timeouts and graceful shutdown, PostgreSQL with pgvector, goose migrations, and a small distroless Docker image that runs as a non-root user.
- **Delivery.** Every pull request runs formatting, `go vet`, tests with the race detector, `golangci-lint` (with gosec) and `govulncheck`. Every merge that changes the backend is deployed (Render for the API, Neon for PostgreSQL).

## API

The full contract is in [`api/openapi.yaml`](api/openapi.yaml) (OpenAPI 3.1). Errors use RFC 9457 Problem Details.

| Method and path | What it does |
| --- | --- |
| `GET /healthz`, `GET /readyz` | Liveness and readiness |
| `POST /api/v1/auth/register` | Create a tenant and its owner |
| `POST /api/v1/auth/login`, `POST /api/v1/auth/logout` | Start and end a session |
| `GET /api/v1/me` | The signed-in user, tenant and role |
| `GET /api/v1/members` | Members of the tenant (admin or owner) |
| `POST /api/v1/documents` | Upload a PDF (`multipart/form-data`, field `file`) |
| `GET /api/v1/documents` | List documents (`limit`, `cursor`, `status`, `q`) |
| `GET /api/v1/documents/{id}` | One document |
| `GET /api/v1/documents/{id}/download` | A 2-minute signed link to the file (R2 only) |
| `DELETE /api/v1/documents/{id}` | Delete a document |

The document endpoints exist only when `STORAGE_DRIVER` is set; otherwise they answer `404`.

## Requirements

- Go 1.26 or newer (needed for the tests and for `make migrate`)
- Docker (also used by the tests, which start real PostgreSQL and S3 servers)
- `make` and a bash shell (on Windows, use Git Bash)

## Run it locally

First, create your local settings. Open `.env` and replace `change-me` with a password (letters and digits only):

```bash
cp .env.example .env
```

### Option 1: everything in Docker

```bash
# Start PostgreSQL and the API (press Ctrl+C to stop)
make dev
```

In another terminal, create the database tables:

```bash
make migrate
```

### Option 2: only PostgreSQL in Docker, the API on your machine

Good for development, because Go recompiles without rebuilding an image.

```bash
make db        # start PostgreSQL
make migrate   # create the database tables
make run       # start the API
```

Do not use both options at the same time: they use the same port (8080).

### Check that it works

The API listens on <http://localhost:8080>:

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
```

Both should answer `200` with `{"status":"ok"}`.

Run `make help` to see all commands.

## Settings

The API reads these environment variables (`.env.example` has the local values). The `R2_*` values are secrets: keep them out of Git.

| Variable | Meaning |
| --- | --- |
| `DATABASE_URL` | PostgreSQL connection string |
| `PORT` | Port to listen on (default `8080`) |
| `COOKIE_SECURE` | `false` only for plain HTTP in development (default `true`) |
| `TRUSTED_ORIGINS` | Other origins allowed to write, for example a front end on another domain |
| `TRUSTED_PROXY_HOPS` | How many of our reverse proxies sit in front of the API |
| `STORAGE_DRIVER` | Empty turns the document endpoints off. `local` keeps files in a folder. `r2` uses Cloudflare R2 |
| `STORAGE_DIR` | The folder for `local` |
| `R2_ENDPOINT`, `R2_BUCKET`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY` | The bucket for `r2` |

A wrong or missing value stops the API at startup with a message that names the variable.

## Tests

```bash
make test        # all backend tests
make test-race   # same, with the race detector (needs a 64-bit C compiler)
```

The tests start throwaway containers: PostgreSQL with pgvector for the database tests and an S3-compatible server (Adobe S3Mock) for the R2 storage. Docker must be running.

## Project layout

```text
api/           OpenAPI contract
backend/       Go code (API, Dockerfile, database migrations and queries)
  cmd/api/       program entry point and wiring
  internal/      auth, document, member, storage, store (generated SQL code), tenant, platform
compose.yaml   PostgreSQL and the API for local development
Makefile       shortcuts for the common commands
.github/       GitHub Actions workflows (CI and deploy)
```

## License

MIT
