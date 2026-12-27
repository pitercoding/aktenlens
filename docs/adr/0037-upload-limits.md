# 0037. Limit documents per tenant and uploads per user

Status: accepted.

## Context

Registration is open, and every upload keeps a file in R2 and its text in Neon,
both on free plans. The daily AI budget
([ADR 0026](0026-daily-ai-budget-per-tenant.md)) limits AI calls, not storage.

## Decision

- **At most 50 documents per tenant.** The count and the insert happen in one
  transaction that locks the tenant row, so parallel uploads cannot pass the
  limit. One more answers `409` and asks to delete a document first.
- **At most 10 uploads per minute per user**, with the in-memory limiter of
  [ADR 0011](0011-rate-limiting-and-client-ip.md). One more answers `429` with
  `Retry-After`.
- Both numbers are constants, not settings.

## Alternatives considered

- **A quota in bytes:** closer to the real cost, but harder to explain to a
  user. With 10 MiB per file, a count already sets a ceiling.
- **A rate limit only:** slows an abuser down but never stops the growth.

## Consequences

- A tenant keeps at most 500 MiB of files.
- Many tenants mean many limits: there is no global ceiling on storage.
