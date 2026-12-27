# 0001. Use net/http without a web framework

Status: accepted

## Context

The API needs routing, JSON responses and middleware.
Go has popular frameworks (Gin, Echo, Chi), but since Go 1.22 the standard
`net/http` router supports methods and path patterns, for example
`GET /healthz`.

## Decision

Use only the standard library (`net/http`, `http.ServeMux`).

## Alternatives considered

- **Gin / Echo:** faster to start, but they add a dependency and hide how
  HTTP works. This project is also for learning.
- **Chi:** small and close to the standard library, but the standard router
  already covers what we need today.

## Consequences

- No extra dependency to update or scan.
- Middleware (logging, auth, tenant) is written by hand as plain
  `func(http.Handler) http.Handler`.
- If routing becomes too limited later, switching to Chi is easy because it
  uses the same `http.Handler` interface.
  