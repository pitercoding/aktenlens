# 0033. The front end tells the API who the visitor is, with a shared secret

Status: accepted. Extends ADR 0011.

## Context

With the rewrite of ADR 0030, the API saw Vercel's few addresses instead of the
visitor's. Measured in production: all visitors shared the login and sign-up
limits.

## Decision

- `frontend/src/proxy.ts` runs on `/api/v1/auth/*` only. It drops any
  `X-Client-IP` and `X-Proxy-Secret` sent by the visitor and sets them from
  `x-real-ip` (written by Vercel) and `PROXY_SECRET`.
- The API uses that address **only when the secret matches**, comparing hashes
  in constant time. Otherwise it keeps the rule of ADR 0011
  (`TRUSTED_PROXY_HOPS`), so direct calls cannot forge an address.
- The secret has at least 32 characters, is the same in Vercel and Render, and
  never appears in the code or in error messages.

## Alternatives considered

- **Count one more trusted hop:** anyone calling Render directly could choose
  their own address.
- **Proxy every API route:** the proxy would have to buffer uploads.

## Consequences

- Checked in production: through Vercel, the 21st login request from one
  visitor gets 429.
- Without the secret (local, Compose) the limits work as before.
- IPv6 is still limited per exact address (ADR 0011).
