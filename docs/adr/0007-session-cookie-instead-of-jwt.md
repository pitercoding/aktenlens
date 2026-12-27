# 0007. Server-side sessions in an HttpOnly cookie instead of JWT

Status: accepted

## Context

Users sign in with e-mail and password, and the browser must prove who it is
on every request. A logout must really end the session, and a stolen database
must not hand out working sessions.

## Decision

- The session token is 32 random bytes from `crypto/rand`, encoded as
  base64url (43 characters). It is opaque: it carries no data.
- The database stores only the **SHA-256 of the token** (`sessions.token_hash`,
  with a CHECK for exactly 32 bytes). A fast, unsalted hash is correct here:
  the token has 256 random bits, and the row is found by that hash.
- The token travels in the `aktenlens_session` cookie: `HttpOnly`, `Secure`
  (HTTPS only), `SameSite=Lax`, `Path=/`.
- A session lasts 7 days from login (fixed, not renewed on use). Logout deletes
  the row, so the token stops working on the server.
- `Secure` is configurable (`COOKIE_SECURE`, default true) because local
  development runs on plain HTTP.

## Alternatives considered

- **JWT:** no database lookup, but it cannot be revoked before it expires, and
  a logout would only delete a client-side copy. Signing keys also need care.
- **Token in `localStorage`:** JavaScript can read it, so any XSS steals the
  session. An `HttpOnly` cookie cannot be read by scripts.
- **Sliding expiry (renew on every use):** friendlier, but harder to reason
  about. It can be added later without changing the schema.
- **`__Host-` cookie prefix:** stronger, but it requires `Secure`, which breaks
  local HTTP development.

## Consequences

- Every authenticated request costs one query (session, user and membership in
  a single join). That is acceptable at this scale.
- A role change or a logout applies at once, because nothing is frozen in the
  token.
- Expired sessions stay in the table. A cleanup query is not written yet; the
  index on `expires_at` is already there for it.
- The `__Host-` prefix and sliding expiry are open options for later.
