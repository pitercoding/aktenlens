# 0035. Prometheus metrics on an internal port, local stack only

Status: accepted.

## Context

Nobody knew the queue depth, the failure rate or the latency. The project runs
on free plans, and the public API must not expose internal numbers.

## Decision

- `prometheus/client_golang` with our own registry.
- `GET /metrics` on a separate listener (`METRICS_ADDR`, empty turns it off).
- Labels are bounded: method, route pattern, status, job kind and result. No
  tenant or document ids (privacy and cardinality).
- The queue is measured when Prometheus asks, with a query that counts jobs of
  all tenants and has a timeout.
- Job counters start at zero, so `increase()` sees the first job.
- Prometheus and Grafana only in Docker Compose, in the `observability` profile.

## Alternatives considered

- **`/metrics` on the public port with a token:** one mistake exposes it.
- **A hosted service (Grafana Cloud):** another account and secret, for a demo
  with little traffic.

## Consequences

- Production has no dashboards and no alerts. Turning metrics on there needs a
  collector that reaches the internal port.
