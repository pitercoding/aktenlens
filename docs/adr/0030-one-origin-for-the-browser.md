# 0030. The browser talks to one origin, and Next.js forwards the API calls

Status: accepted

## Context

The front end runs on Vercel and the API on Render: two different sites. The
session is a `SameSite=Lax` cookie (ADR 0007), which the browser does not send
on cross-site requests made by scripts.

## Decision

- Next.js **rewrites `/api/*`** to the API. The browser only sees the front
  end, so the cookie is first-party and no CORS is needed. `apiFetch` accepts
  only paths that start with `/api/`.
- `BACKEND_URL` is **read at build time** (Vercel and Docker). A Vercel
  production build fails without it, and it is set for Production only, so
  previews never use the production data.
- The API keeps its CSRF protection (ADR 0012), with `TRUSTED_ORIGINS` set to
  the Vercel address.
- Security headers on every page: CSP, `frame-ancestors 'none'`, `nosniff`,
  `Referrer-Policy: same-origin`, `Permissions-Policy`. Vercel adds HSTS.
- The rewrite waits 60 s (`proxyTimeout`), above the 50 s a question may take.

## Alternatives considered

- **CORS with `SameSite=None`:** weakens the cookie and depends on third-party
  cookies, which browsers are blocking.
- **A custom domain with two subdomains:** clean, but costs money.
- **A nonce based CSP:** stricter, but every page becomes dynamic.

## Consequences

- Uploads pass through Vercel. A 10 MiB upload was verified in production.
- Scripts allow `'unsafe-inline'`, because Next.js writes inline scripts into
  static pages. Pages never render HTML from users or documents. A nonce is a
  possible improvement.
- Changing the API address needs a new build.
