# Architecture decision records

Each record explains one decision: the context, what was chosen, the
alternatives and the consequences. A record is not rewritten when things change;
a note or a newer record says what came after.

Some records mention phases, the milestones the project was built in: 1 accounts
and tenants, 2 documents, 3 background processing, 4 AI analysis, 5 questions,
6 front end, 7 observability.

## Foundations and delivery

| ADR | Decision |
| --- | --- |
| [0001](0001-net-http-without-framework.md) | Use net/http without a web framework |
| [0002](0002-pgx-sqlc-goose.md) | Use pgx, sqlc and goose instead of an ORM |
| [0004](0004-ruleset-and-squash-merge.md) | Protect main with a ruleset and squash-merge pull requests |
| [0005](0005-free-deploy-neon-render.md) | Deploy for free with Neon and Render |
| [0006](0006-version-in-healthz.md) | Report the build version in /healthz and smoke-test every deploy |
| [0038](0038-database-backups.md) | Back up the database by hand and test the restore |
| [0003](0003-distroless-image.md) | Ship the API in a distroless, non-root image (superseded by 0019) |
| [0019](0019-embedded-worker-and-debian-image.md) | Run the worker inside the API, in a Debian slim image |

## Accounts, tenants and security

| ADR | Decision |
| --- | --- |
| [0007](0007-session-cookie-instead-of-jwt.md) | Server-side sessions in an HttpOnly cookie instead of JWT |
| [0008](0008-argon2id-password-hashing.md) | Hash passwords with argon2id in the PHC string format |
| [0009](0009-one-user-one-tenant-in-phase-1.md) | One user belongs to one tenant in phase 1 |
| [0010](0010-tenant-isolation-and-roles.md) | Tenant isolation: the tenant comes from the session, never from the request |
| [0011](0011-rate-limiting-and-client-ip.md) | Rate limit sign-up and sign-in in memory, and read the client IP safely |
| [0033](0033-client-ip-behind-the-front-end.md) | The front end tells the API who the visitor is, with a shared secret |
| [0012](0012-csrf-protection.md) | CSRF protection with http.CrossOriginProtection |
| [0032](0032-members-are-added-with-an-initial-password.md) | Members are added by an owner or admin, with an initial password |

## API and code layout

| ADR | Decision |
| --- | --- |
| [0013](0013-package-layout.md) | Package layout: sqlc store, feature packages on top of auth |
| [0014](0014-api-conventions-and-contract.md) | API conventions: Problem Details, strict JSON and a hand-written OpenAPI contract |
| [0018](0018-keyset-pagination-and-search.md) | Keyset pagination and file name search |

## Documents and storage

| ADR | Decision |
| --- | --- |
| [0015](0015-upload-pipeline-and-compensation.md) | Upload pipeline: spool, store, then save the row |
| [0016](0016-storage-interface-r2-and-download-links.md) | Storage interface, Cloudflare R2 and download links |
| [0017](0017-document-access-rules-and-audit.md) | Document access rules, delete order and audit log |
| [0037](0037-upload-limits.md) | Limit documents per tenant and uploads per user |

## Background processing

| ADR | Decision |
| --- | --- |
| [0021](0021-job-queue-in-postgres.md) | Job queue in Postgres |
| [0023](0023-worker-pool-and-job-handlers.md) | Worker pool and job handler rules |
| [0020](0020-reprocess-restarts-the-job.md) | Reprocess restarts the job row of the document |
| [0022](0022-pdf-text-extraction.md) | PDF text extraction: untrusted input, strict limits |

## AI

| ADR | Decision |
| --- | --- |
| [0024](0024-openai-structured-outputs-behind-an-interface.md) | OpenAI Structured Outputs behind an Extractor interface |
| [0025](0025-untrusted-ai-input-and-output.md) | The document and the AI answer are both untrusted |
| [0026](0026-daily-ai-budget-per-tenant.md) | A daily AI budget per tenant, counted in the database |
| [0027](0027-chunking-and-embeddings.md) | Documents are searched by chunks and their embeddings |
| [0028](0028-exact-vector-search.md) | The vector search is exact, without an approximate index |
| [0029](0029-rag-answers-with-citations.md) | Questions are answered from excerpts, with citations built by the server |

## Front end

| ADR | Decision |
| --- | --- |
| [0030](0030-one-origin-for-the-browser.md) | The browser talks to one origin, and Next.js forwards the API calls |
| [0031](0031-client-side-data-and-hand-made-components.md) | The front end loads data in the browser, with few dependencies |

## Observability

| ADR | Decision |
| --- | --- |
| [0034](0034-structured-logs-with-a-request-id.md) | Structured logs with a request id |
| [0035](0035-metrics-on-an-internal-port.md) | Prometheus metrics on an internal port, local stack only |
| [0036](0036-one-trace-through-the-job-queue.md) | One trace from the API to the worker, through the job table |
