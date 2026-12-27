# 0012. CSRF protection with http.CrossOriginProtection

Status: accepted

## Context

The session lives in a cookie, and browsers attach cookies to requests that a
malicious page starts. A hidden form could call `POST /auth/logout` or any
future write endpoint as the signed-in user.

## Decision

- Wrap the **whole mux** with the standard library's
  `http.CrossOriginProtection` (Go 1.25+), built by `platform.CSRFProtection`.
  A route added later cannot forget it.
- It blocks `POST`, `PUT`, `PATCH` and `DELETE` that the browser reports as
  coming from another site (`Sec-Fetch-Site`, or `Origin` against `Host` for
  older browsers). `GET`, `HEAD` and `OPTIONS` always pass, so they must never
  change data.
- Blocked requests get a `403` Problem Details response.
- Other origins that may write (for example a frontend on another domain) come
  from `TRUSTED_ORIGINS` (comma separated, exact `scheme://host[:port]`). An
  invalid value stops the API at startup.
- Defence in layers: the cookie is `SameSite=Lax`, and every body must be
  `application/json`, which a plain HTML form cannot send.

## Alternatives considered

- **Synchronizer token or double-submit cookie:** the classic defence, but it
  needs state or frontend work, and modern browsers make it unnecessary.
- **Rely on `SameSite=Lax` only:** a good base, but it is a single layer.

## Consequences

- Requests with neither `Sec-Fetch-Site` nor `Origin` (curl, scripts) pass:
  they are not browser requests.
- For very old browsers without `Sec-Fetch-Site`, `Origin` equal to `Host` is
  accepted (a documented fail-open of the standard library).
- This is not CORS. CORS decides who can **read** responses; it is not
  configured. The front end reaches the API on its own origin through a Next.js
  rewrite ([ADR 0030](0030-one-origin-for-the-browser.md)).
