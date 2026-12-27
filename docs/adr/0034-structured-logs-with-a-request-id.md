# 0034. Structured logs with a request id

Status: accepted.

## Context

The logs were free text (`log.Printf`): they could not be filtered, and the
lines of one request could not be told apart from the others.

## Decision

- `log/slog` from the standard library, JSON by default (`LOG_FORMAT=text` for a
  terminal).
- The server creates the request id and returns it in `X-Request-ID`. An id sent
  by the client is not trusted.
- A handler around the slog handler reads the id, the tenant, the user and the
  trace id from the `context.Context`, so call sites only pass the context.
- One access log line per request, with the route pattern instead of the path.
- A panic becomes a 500; only its type is logged, never its value.

## Alternatives considered

- **zap or zerolog:** faster, but a dependency we do not need at this size.
- **Passing a logger through every function:** noisier than the context.

## Consequences

- Linted with `sloglint`: a function that has a context must log with it.
- No search across logs beyond what Render offers.
