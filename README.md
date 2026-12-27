# Aktenlens

[![Backend CI](https://github.com/pitercoding/aktenlens/actions/workflows/ci-backend.yml/badge.svg)](https://github.com/pitercoding/aktenlens/actions/workflows/ci-backend.yml)
[![Frontend CI](https://github.com/pitercoding/aktenlens/actions/workflows/ci-frontend.yml/badge.svg)](https://github.com/pitercoding/aktenlens/actions/workflows/ci-frontend.yml)
[![E2E CI](https://github.com/pitercoding/aktenlens/actions/workflows/ci-e2e.yml/badge.svg)](https://github.com/pitercoding/aktenlens/actions/workflows/ci-e2e.yml)
[![Deploy](https://github.com/pitercoding/aktenlens/actions/workflows/deploy.yml/badge.svg)](https://github.com/pitercoding/aktenlens/actions/workflows/deploy.yml)

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![Next.js](https://img.shields.io/badge/Next.js-16-000000?logo=nextdotjs&logoColor=white)
![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=black)
![TypeScript](https://img.shields.io/badge/TypeScript-5-3178C6?logo=typescript&logoColor=white)
![Tailwind CSS](https://img.shields.io/badge/Tailwind_CSS-4-06B6D4?logo=tailwindcss&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-16-4169E1?logo=postgresql&logoColor=white)
![pgvector](https://img.shields.io/badge/pgvector-vector_search-4169E1?logo=postgresql&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-Compose-2496ED?logo=docker&logoColor=white)
![OpenAI](https://img.shields.io/badge/OpenAI-API-412991?logo=openai&logoColor=white)
![OpenAPI](https://img.shields.io/badge/OpenAPI-3.1-6BA539?logo=openapiinitiative&logoColor=white)
![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-tracing-000000?logo=opentelemetry&logoColor=white)
![Prometheus](https://img.shields.io/badge/Prometheus-metrics-E6522C?logo=prometheus&logoColor=white)
![Grafana](https://img.shields.io/badge/Grafana-dashboards-F46800?logo=grafana&logoColor=white)
![Playwright](https://img.shields.io/badge/Playwright-E2E-2EAD33?logo=playwright&logoColor=white)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

Multi-tenant AI document intelligence. A company uploads its PDF documents, the system extracts the key facts, and its members filter them and ask questions that are answered with citations.

**[Live demo](https://aktenlens.vercel.app)** | **[API reference](https://petstore.swagger.io/?url=https://raw.githubusercontent.com/pitercoding/aktenlens/main/api/openapi.yaml)** | **[Architecture decisions](docs/adr/README.md)**

![A question about a service agreement, the answer and the text it was taken from](docs/images/ask.jpg)

## Try it

1. Open the [live demo](https://aktenlens.vercel.app) and create an account. This creates your company; there is no e-mail confirmation. Use a password you use nowhere else.
2. Upload the sample documents: [service agreement](frontend/public/samples/service-agreement.pdf), [invoice](frontend/public/samples/invoice.pdf) and [insurance policy](frontend/public/samples/insurance-policy.pdf).
3. When a document is "Ready", open it to see what the AI extracted.
4. Ask "When does the service agreement end, and what is the notice period?" and check the sources.
5. Add a member and sign in as them to see the roles.

The free server sleeps when idle, so the first request can take about a minute. Each company can process 5 documents and ask 5 questions per day, and can keep up to 50 documents. **Upload only fictitious documents:** their text is sent to OpenAI.

## Features

- **Tenants and roles.** Owner, admin and member. The tenant comes from the session, never from the request.
- **Documents.** PDF upload checked by content, filtered list with live status, short-lived download links, delete and reprocess, audit log.
- **AI extraction.** Type, parties, amount, dates and notice period, as strict JSON validated again in Go.
- **Questions with citations.** Vector search inside the tenant; the server builds the citations from its own data.
- **Cost limits.** Daily AI limits per tenant, upload and request rate limits.
- **Observability.** Structured logs, Prometheus metrics and one trace from the upload to the worker.

## Screenshots

Local build with the real AI provider and fictitious data.

| Documents | Extracted data |
| --- | --- |
| ![List of documents with upload and filters](docs/images/documents.jpg) | ![Type, parties, amount, dates and notice period of a contract](docs/images/document-detail.jpg) |

| Members |
| --- |
| ![Members of a company with their roles](docs/images/members.jpg) |

## Architecture

```mermaid
flowchart LR
  B[Browser] -->|HTTPS| W[Next.js on Vercel]
  W -->|/api/*| A[Go API and worker on Render]
  A --> P[(PostgreSQL on Neon<br/>data, job queue, vectors)]
  A --> S[(Cloudflare R2<br/>PDF files)]
  A --> O[OpenAI]
  B -.->|signed link| S
```

A document moves through the job queue:

```text
upload -> uploaded -> text_extracted -> analyzed -> ready
          (pdftotext)  (AI extraction)  (chunks and embeddings)
```

Main decisions, each with its alternatives in the [records](docs/adr/README.md):

- Go standard library for HTTP, `pgx` and `sqlc` for typed SQL, no web framework and no AI SDK.
- PostgreSQL does three jobs: data, job queue (`SKIP LOCKED`) and exact vector search.
- One origin for the browser, so the session cookie stays `SameSite=Lax` without CORS.
- Documents and model answers are untrusted input: delimited, validated and never executed.
- AI behind interfaces with a fake implementation, so tests need no API key.

## Run it locally

You need Docker, Go 1.26, `make` and a bash shell (Git Bash on Windows). For the front end tests you also need Node.js 22, after `make web-install`.

```bash
cp .env.example .env   # then replace "change-me" with a password (letters and digits)
make dev               # PostgreSQL, API, worker and front end
make migrate           # in another terminal
```

Open http://localhost:3000. The default AI is a fake that returns fixed sample values: it needs no key and costs nothing. To use OpenAI, set `LLM_PROVIDER`, `OPENAI_API_KEY` and `OPENAI_MODEL` in `.env`, and set a spend limit in the OpenAI dashboard. Download links work only with R2 storage.

Every setting is explained in [`.env.example`](.env.example). `make help` lists all commands.

## Tests

```bash
make test          # backend and front end
make e2e           # browser tests, with "make dev" running (needs Google Chrome)
make backup-test   # database backup and restore
```

Backend tests start real PostgreSQL and S3-compatible containers, and never call an AI provider. Every pull request also runs `golangci-lint`, `govulncheck` and a Trivy scan of the image. A merge that changes the backend runs the migrations, deploys and checks that the new version answers.

## Observability

`make observability` adds Grafana (http://localhost:3001), Jaeger (http://localhost:16686) and Prometheus (http://localhost:9090) to the local stack. Logs, metric labels and traces never hold document text, questions, e-mail or IP addresses. The pictures come from a run with the fake AI.

![Grafana dashboard with request rate, latency, queue and job attempts](docs/images/dashboard.jpg)

![Jaeger trace of an upload, from the API request to the embedding job](docs/images/trace.jpg)

## Known limitations

- English interface only, no dark mode.
- No OCR: only PDFs with text, up to 10 MiB, and the first 200 pages are read.
- No virus scan, and the PDF tool is not sandboxed.
- No e-mail: passwords cannot be changed or reset, and members and accounts cannot be removed.
- A citation is a whole chunk of text, and an answer can be wrong even with a real citation.
- Rate limits live in memory and work with one instance only.
- Metrics and traces run only locally. Production has logs, without dashboards or alerts.
- Database backups are manual and do not include the files in R2.

## Project layout

```text
api/        OpenAPI contract
backend/    Go: cmd/ (API and worker), internal/ (features), db/ (migrations and queries)
frontend/   Next.js, TypeScript, Tailwind CSS, TanStack Query
deploy/     backup scripts, smoke test, observability settings
docs/       architecture decision records and images
```

## License

[MIT](LICENSE)

## Author

**Piter Gomes**, Computer Science student and full-stack developer

[Email](mailto:piterg.bio@gmail.com) | [LinkedIn](https://www.linkedin.com/in/piter-gomes-4a39281a1/) | [GitHub](https://github.com/pitercoding) | [Portfolio](https://portfolio-pitergomes.vercel.app/)
