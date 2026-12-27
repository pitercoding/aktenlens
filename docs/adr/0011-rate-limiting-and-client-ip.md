# 0011. Rate limit sign-up and sign-in in memory, and read the client IP safely

Status: accepted. Extended by [0033](0033-client-ip-behind-the-front-end.md).

## Context

Without a limit, an attacker can try millions of passwords on `/login` or
create accounts in bulk on `/register`. The API runs as one instance on
Render, behind Cloudflare and Render's own proxy, so the address Go sees is a
proxy's, not the client's.

## Decision

- A small in-memory limiter (`platform.Limiter`): a **sliding window log**,
  exact (no burst at a window boundary), safe for concurrent use, with an
  injectable clock for tests. Blocked attempts are not recorded, so hammering
  does not extend a block. Idle keys are swept at most once per window.
- Limits (every attempt counts, right or wrong):

  | Endpoint | Per IP | Per e-mail |
  | --- | --- | --- |
  | login | 20 per 15 min | 5 per 15 min |
  | register | 5 per hour | 3 per hour |

- Answer `429` with `Retry-After`. The IP is checked before the body is read.
  The e-mail key is the SHA-256 of the normalized e-mail: fixed size, and the
  address is not kept in memory.
- Limits are on by default in `NewHandler`: forgetting an option cannot leave
  login open.
- **Client IP** (`platform.ClientIP`): with `TRUSTED_PROXY_HOPS=N`, take the
  Nth entry from the **right** of `X-Forwarded-For`. Each of our proxies
  appends to the end, so entries on the left can be forged. With 0 the header
  is ignored. A missing or malformed header falls back to the connection
  address.
- **Measured on 2026-12-15:** on Render (behind Cloudflare) the infrastructure
  adds exactly 3 entries. With hops 1 and 2 the key kept changing (it is a
  proxy address); with 3 it was stable and ignored forged headers; with 4 it
  became the forged value. `TRUSTED_PROXY_HOPS=3` is set in Render. It had
  been 1, which limited per intermediate server and not per person.
- **Not verified:** that the stable key is the client's own address. The test
  from a second network was inconclusive. By design Cloudflare writes the
  client IP as the first entry, so it is very likely right.

## Alternatives considered

- **Fixed window counter:** simpler, but allows twice the limit around the
  boundary.
- **Redis or a database table:** needed only with several instances.
- **Read `CF-Connecting-IP`:** written by Cloudflare and not forgeable, so
  there would be no hop number to maintain. It ties the code to Cloudflare.
- **Trust the first `X-Forwarded-For` entry:** forgeable by anyone.

## Consequences

- The per-e-mail limit lets someone block a victim's logins for up to 15
  minutes by failing on purpose. Accepted for a portfolio project; a real
  product would add a CAPTCHA or progressive delays.
- A restart resets all counters, and only one instance works correctly.
- The hop count depends on Render's setup. If the platform changes, repeat the
  experiment (the same forged-header probes with hops 1, 2, 3 and 4).
- IPv6 is limited per exact address. Grouping by /64 is a known improvement.
- Blocked requests appear in the access log with status `429`
  ([ADR 0034](0034-structured-logs-with-a-request-id.md)).
