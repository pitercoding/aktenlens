# 0014. API conventions: Problem Details, strict JSON and a hand-written OpenAPI contract

Status: accepted

## Context

Clients need predictable errors, the server must treat every request body as
untrusted, and the API needs a written contract for the future frontend.

## Decision

- **Errors** are RFC 9457 Problem Details (`application/problem+json`, with
  `type: about:blank`). The `detail` text is written by us and safe to show.
  Internal errors are logged and the client only sees "an unexpected error
  occurred".
- **Status codes:** `400` for a body that cannot be read, `422` for a body that
  is valid JSON but breaks the rules (all invalid fields are listed in
  `errors`), `401` for no session, `403` for a role that is too low or a
  blocked cross-site request, `409` for an e-mail already registered, `413`,
  `415` and `429` as described in the other ADRs.
- **Strict JSON input** (`platform.DecodeJSON`): `Content-Type` must be
  `application/json`, the body at most 1 MiB, no unknown fields (blocks mass
  assignment such as a client sending `role`) and exactly one JSON value.
- Request and response structs live in the handler, separate from the service
  types, and are converted field for field, so a new internal field cannot
  reach the API by accident.
- **Contract-first OpenAPI 3.1** in `api/openapi.yaml`, written by hand. It
  was checked once against the running API with a throwaway test: status,
  content type, headers and body shape of every documented answer.
- Sign-up answers `409` for an existing e-mail. That reveals the account
  exists; with no e-mail verification yet, the rate limit is the mitigation.
  Login uses one message for both failures.

## Alternatives considered

- **A custom error JSON:** easy, but not a standard that tools understand.
- **Generate the contract from the code (as springdoc does):** the contract
  becomes a side effect, and drift is hidden.
- **`400` for every validation error:** simpler, but a client cannot tell
  "unreadable" from "invalid data".

## Consequences

- The contract is **not enforced by CI**, so it can drift from the code. CI only
  checks that the front-end types match the contract (ADR 0031). A contract test
  against the running API is not written.
- The `500` and `503` answers of the contract were not exercised by the check.
- A validation error exposes field names; passwords and tokens never appear in
  any response or log.
