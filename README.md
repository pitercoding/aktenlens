# Aktenlens

[![ci-backend](https://github.com/pitercoding/aktenlens/actions/workflows/ci-backend.yml/badge.svg)](https://github.com/pitercoding/aktenlens/actions/workflows/ci-backend.yml)

Aktenlens is a multi-tenant AI document intelligence platform: a company uploads its PDF documents, the system reads them and extracts the key facts, and its members filter them and ask questions that are answered with citations.

## Try it live

**https://aktenlens.vercel.app**

1. **Create your own account.** It creates your company; no e-mail confirmation is needed. Use a password you do not use anywhere else.
2. **Upload the sample documents:** [service agreement](frontend/public/samples/service-agreement.pdf), [invoice](frontend/public/samples/invoice.pdf) and [insurance policy](frontend/public/samples/insurance-policy.pdf). They are also on the sign-in page.
3. **Wait for "Ready"**, then open a document to see what the AI extracted.
4. **Ask** a question, for example "When does the service agreement end, and what is the notice period?", and check the sources.
5. **Members:** add a second person and sign in as them, to see the roles.

Good to know: the free server sleeps when idle, so the first request can take about a minute. Each company can process 5 documents and ask 5 questions per day. Upload only fictitious documents: their text is sent to OpenAI.

## Screenshots

Taken in production with the sample documents above.

### Ask a question and check the sources

![A question about the service agreement, the answer and the text it was taken from](docs/images/ask.jpg)

### Documents

![The list of the three sample documents, with upload and filters](docs/images/documents.jpg)

### What the AI extracted

![Type, parties, amount, dates and notice period of the service agreement](docs/images/document-detail.jpg)

## What works today

- **Web front end.** Sign up and sign in, upload by button or drag and drop, filtered document list with live status, extracted data, download, questions with sources and member management. It works on phones.
- **Accounts and tenants.** Sign up creates a company (a tenant) and its owner. Sign in uses a server-side session in an `HttpOnly` cookie. Passwords are hashed with argon2id. Roles are `owner`, `admin` and `member`. Every query is filtered by tenant, rate limits protect sign up and sign in, and cross-site writes are blocked (CSRF).
- **Documents (PDF).** Upload one PDF (up to 10 MiB, checked by content), list with cursor pagination and filters, get a short-lived download link, and delete. The same file cannot be uploaded twice in one tenant. Important actions are written to an audit log (ids only).
- **Background processing.** A job queue in PostgreSQL (`FOR UPDATE SKIP LOCKED`) with retries, backoff, dead jobs and graceful shutdown. An admin can reprocess a stuck or failed document.
- **AI extraction.** Document type, parties, amount, dates and notice period, returned in a strict JSON schema and validated again in Go. The list can be filtered by type and by expiry date.
- **Questions with citations.** The text is cut into chunks and stored as vectors with pgvector. A question finds the closest chunks of the tenant, and the model answers from those only. The server builds the citations from its own rows. When the documents do not say, the answer is "not answered".
- **Cost limits.** A daily limit per tenant for processing and another for questions, reserved before the AI is called.
- **Observability.** JSON logs with a request id, Prometheus metrics, and OpenTelemetry traces that follow an upload from the API to the worker ([details](#observability)).

## How it works

```text
upload -> uploaded -> text_extracted -> analyzed -> ready
          (pdftotext)  (extraction)      (chunks and embeddings)

question -> embedding -> closest chunks of the tenant -> model -> answer + citations
```

A step that fails for good leaves the document as `failed`.

Some decisions worth knowing:

- **One origin for the browser.** Next.js forwards `/api/*` to the Go API, so the session cookie stays `SameSite=Lax` and no CORS is needed.
- **Go standard library** for HTTP, `pgx` + `sqlc` for typed SQL and `goose` for migrations. No web framework and no AI SDK.
- **PostgreSQL does three jobs:** data, job queue and vector search.
- **Exact vector search**, without an approximate index, so a tenant filter never hides a match.
- **Documents and model answers are untrusted input.** Prompts delimit the text, answers are checked against a schema and are never executed, and text and questions stay out of the logs.
- **AI behind interfaces**, with a fake implementation: tests and local development need no API key and cost nothing.

## API

The full contract is in [`api/openapi.yaml`](api/openapi.yaml) (OpenAPI 3.1). Errors use RFC 9457 Problem Details.

| Method and path | What it does |
| --- | --- |
| `GET /healthz`, `GET /readyz` | Liveness and readiness |
| `POST /api/v1/auth/register` | Create a tenant and its owner |
| `POST /api/v1/auth/login`, `POST /api/v1/auth/logout` | Start and end a session |
| `GET /api/v1/me` | The signed-in user, tenant and role |
| `GET /api/v1/members` | Members of the tenant, 10 per page (admin or owner) |
| `POST /api/v1/members` | Add a member with an initial password (admin or owner) |
| `POST /api/v1/documents` | Upload a PDF (`multipart/form-data`, field `file`) |
| `GET /api/v1/documents` | List documents (`limit`, `cursor`, `status`, `q`, `type`, `expires_after`, `expires_before`) |
| `GET /api/v1/documents/{id}` | One document and what was extracted from it |
| `GET /api/v1/documents/{id}/download` | A 2-minute signed link to the file (R2 only) |
| `POST /api/v1/documents/{id}/reprocess` | Run the broken step again (admin or owner) |
| `DELETE /api/v1/documents/{id}` | Delete a document (members delete their own uploads) |
| `POST /api/v1/ask` | Ask a question, get an answer with citations |

The document and question endpoints exist only when `STORAGE_DRIVER` is set; otherwise they answer `404`.

## Requirements

- Go 1.26 or newer (needed for the tests and for `make migrate`)
- Docker (also used by the tests, which start real PostgreSQL and S3 servers)
- Node.js 22 (for the front end)
- `make` and a bash shell (on Windows, use Git Bash)

## Run it locally

First, create your local settings. Open `.env` and replace `change-me` with a password (letters and digits only):

```bash
cp .env.example .env
```

### Option 1: everything in Docker

```bash
make dev       # PostgreSQL, API, worker and front end (Ctrl+C to stop)
```

The app is then at http://localhost:3000.

In another terminal, create the database tables:

```bash
make migrate
```

### Option 2: only PostgreSQL in Docker

Good for development, because Go recompiles without rebuilding an image.

```bash
make db        # start PostgreSQL
make migrate   # create the database tables
make run       # start the API
```

To process documents, also run `make worker` in another terminal, or set `WORKER_EMBEDDED=true` in `.env`. Both need `pdftotext` (Poppler) installed.

Do not use both options at the same time: they use the same port (8080).

### Front end with hot reload

To change the front end, start only the backend with `make backend` (instead of `make dev`, which uses port 3000 too) and, in another terminal:

```bash
make web-install   # once
make web           # http://localhost:3000
```

The local storage cannot make download links, so "Download" only works with R2.

### Try the API

The default `LLM_PROVIDER=fake` needs no API key. Its extraction and answers are fixed sample values: it shows the flow, not the quality of the AI.

```bash
API=http://localhost:8080

# Create a company and sign in
curl -X POST $API/api/v1/auth/register -H 'Content-Type: application/json' \
  -d '{"tenant_name":"Acme GmbH","email":"alice@example.com","password":"a-long-password"}'
curl -c cookies.txt -X POST $API/api/v1/auth/login -H 'Content-Type: application/json' \
  -d '{"email":"alice@example.com","password":"a-long-password"}'

# Upload a fictitious contract, then repeat the list until its status is "ready"
curl -b cookies.txt -F "file=@testdata/contract.pdf" $API/api/v1/documents
curl -b cookies.txt "$API/api/v1/documents?expires_before=2027-01-01"

curl -b cookies.txt -X POST $API/api/v1/ask -H 'Content-Type: application/json' \
  -d '{"question":"When does the contract end?"}'
```

To use OpenAI, set `LLM_PROVIDER=openai`, `OPENAI_API_KEY` and `OPENAI_MODEL` in `.env`. The text of the documents and the questions are then sent to OpenAI, so use fictitious documents, and set a monthly spend limit in the OpenAI dashboard.

Run `make help` to see all commands.

## Observability

Three questions, three tools:

| Question | Signal | Where |
| --- | --- | --- |
| What happened? | Structured logs (`log/slog`) | Terminal; in production, the Render logs |
| How often, and how slow? | Prometheus metrics | Grafana, local only |
| Where did the time go? | OpenTelemetry traces | Jaeger, local only |

```bash
make observability   # the app, plus Prometheus, Grafana and Jaeger
make migrate         # in another terminal, the first time
```

| Tool | Address |
| --- | --- |
| Grafana, with the "Aktenlens" dashboard | http://localhost:3001 |
| Jaeger | http://localhost:16686 |
| Prometheus | http://localhost:9090 |

`make observability-stop` stops everything. `docker compose --profile observability down` also removes the containers; a plain `docker compose down` leaves these three behind. Do not add `-v` unless you want to delete all local data, the database included.

The pictures below come from a local run with the fake AI, so its calls take almost no time.

**Metrics:** requests, errors and latency per route, the job queue, job attempts and dead jobs.

![Grafana dashboard with request rate, latency, queue, job attempts and memory](docs/images/dashboard.jpg)

**One upload, one trace:** the API request, then the three jobs in the worker, with their database queries, the PDF extraction and the AI calls.

![Jaeger trace of an upload, from the API request to the embedding job](docs/images/trace.jpg)

How it works:

- **Logs.** Every line written while serving a request carries the same `request_id`, also returned in the `X-Request-ID` header. Each request logs its method, route, status, size, duration and, when signed in, tenant and user ids.
- **Metrics.** `GET /metrics` is served on a separate port (`METRICS_ADDR`), never on the public one. Labels hold no tenant or document ids.
- **Traces.** The job queue is a table, so the W3C `traceparent` travels in a column of the job, and the worker continues the trace of the request.
- **Privacy.** The application puts no document text, questions, answers, SQL, query strings, e-mail addresses or IP addresses into its logs, metric labels or spans.

## Settings

The programs read these environment variables ([`.env.example`](.env.example) explains each one). The keys are secrets: keep them out of Git.

| Variable | Meaning |
| --- | --- |
| `DATABASE_URL` | PostgreSQL connection string |
| `PORT` | Port to listen on (default `8080`) |
| `LOG_FORMAT`, `LOG_LEVEL` | `json` (default) or `text`; `debug`, `info` (default), `warn` or `error` |
| `METRICS_ADDR` | Address of `GET /metrics`, such as `127.0.0.1:9090`. Empty (default) turns metrics off |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | OTLP/HTTP collector, such as `http://127.0.0.1:4318`. Empty (default) turns tracing off |
| `COOKIE_SECURE` | `false` only for plain HTTP in development (default `true`) |
| `TRUSTED_ORIGINS` | Other origins allowed to write, for example a front end on another domain |
| `TRUSTED_PROXY_HOPS` | How many of our reverse proxies sit in front of the API |
| `STORAGE_DRIVER` | Empty turns the document endpoints off. `local` keeps files in a folder. `r2` uses Cloudflare R2 |
| `STORAGE_DIR` | The folder for `local` |
| `R2_ENDPOINT`, `R2_BUCKET`, `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY` | The bucket for `r2` |
| `WORKER_EMBEDDED`, `WORKER_CONCURRENCY`, `WORKER_POLL_INTERVAL`, `WORKER_PDF_MEMORY_MB` | Where the worker runs and how much it may use |
| `LLM_PROVIDER` | `fake` (default) or `openai` |
| `OPENAI_API_KEY`, `OPENAI_MODEL`, `OPENAI_EMBEDDING_MODEL`, `OPENAI_BASE_URL` | The OpenAI account and models |
| `LLM_TIMEOUT`, `LLM_MAX_INPUT_CHARS` | Limits of one AI call |
| `LLM_DAILY_CALL_LIMIT`, `LLM_DAILY_ASK_LIMIT` | Calls and questions per tenant per day |

A wrong or missing value stops the program at startup with a message that names the variable.

## Tests

```bash
make test        # backend and front end tests
make test-race   # same, with the race detector (needs a 64-bit C compiler)
```

The tests start throwaway containers: PostgreSQL with pgvector for the database tests and an S3-compatible server (Adobe S3Mock) for the R2 storage. Docker must be running. They never call a real AI provider.

End-to-end tests drive Google Chrome against the whole application, with the fake AI:

```bash
make dev        # terminal 1
make migrate    # terminal 2, then:
make e2e
```

## Delivery

Every pull request runs formatting, `go vet`, tests with the race detector, `golangci-lint` (with gosec), `govulncheck` and an image scan with Trivy, plus lint, type check, tests and build of the front end. Vercel deploys the front end. A merge that changes the backend builds the image, applies the migrations to Neon (PostgreSQL) and deploys to Render, where the worker runs inside the API process. Files are stored in Cloudflare R2.

## Known limitations

- The web interface is in English only, with no dark mode.
- Only PDFs with text: there is no OCR for scans.
- No e-mail: a member gets an initial password from whoever adds them. Passwords cannot be changed or reset, and members cannot be removed yet.
- A citation is a whole chunk of text, not the exact sentence, and an answer can be wrong even with a real citation. Check it.
- Questions have no conversation history.
- Metrics and traces run only locally. Production has the JSON logs, and no dashboards or alerts.

## Project layout

```text
api/           OpenAPI contract
backend/       Go code (Dockerfile, database migrations and queries)
  cmd/           the API and the worker programs
  internal/      auth, member, tenant, document, storage, jobs, worker,
                 extract, analyze, ask, store (generated SQL code), platform,
                 metrics, tracing
frontend/      Next.js app (TypeScript, Tailwind CSS, TanStack Query)
  public/samples/  fictitious PDF files for visitors
testdata/      fictitious PDF files used by the tests
compose.yaml   PostgreSQL, API, worker and front end for local development
deploy/        smoke test of the front end image, Prometheus and Grafana settings
Makefile       shortcuts for the common commands
.github/       GitHub Actions workflows (CI and deploy)
```

## License

The source code is licensed under the [MIT LICENSE](LICENSE).

## Author

**Piter Gomes** — Computer Science Student & Full-Stack Developer

[Email](mailto:piterg.bio@gmail.com) | [LinkedIn](https://www.linkedin.com/in/piter-gomes-4a39281a1/) | [GitHub](https://github.com/pitercoding) | [Portfolio](https://portfolio-pitergomes.vercel.app/)