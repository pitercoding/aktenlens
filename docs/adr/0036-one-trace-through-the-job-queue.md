# 0036. One trace from the API to the worker, through the job table

Status: accepted.

## Context

An upload is finished by three jobs that run later, in another process. There
are no message headers to carry the trace: the queue is a table (ADR 0021).

## Decision

- OpenTelemetry SDK with the OTLP/HTTP exporter; off without
  `OTEL_EXPORTER_OTLP_ENDPOINT`.
- `jobs.traceparent` keeps the W3C context of whoever queued the job. It is
  validated by the W3C parser; an invalid value starts a new trace.
- The job span is a **child** of that context, so one upload is one trace.
- Our own HTTP middleware and pgx tracer. `otelhttp` records the client address,
  the user agent and the raw path. A `traceparent` sent by a client is ignored.
- Database, PDF and AI spans exist only under a request or a job, so queue
  polling creates no traces. No SQL, arguments, text or error messages.
- Jaeger in Docker Compose, pinned to 2.20.0: 2.21 dropped the routes that the
  Grafana data source uses.

## Alternatives considered

- **Span links** (the OpenTelemetry convention for queues): each job would be
  its own trace, harder to read for a chain of three jobs.
- **otelpgx:** another dependency, and it records the SQL.

## Consequences

- A job that is retried much later still belongs to the original trace.
- One span per inserted chunk, so a large PDF gives a long trace.
- Tracing is off in production.
