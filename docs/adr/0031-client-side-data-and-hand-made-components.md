# 0031. The front end loads data in the browser, with few dependencies

Status: accepted

## Context

The application is private (every page needs a session) and small. It is also a
learning project, so the code should show how things work.

## Decision

- **Next.js App Router, data loaded in the browser** with TanStack Query
  (cache, cursor pages, polling while a document is processed). A 401 anywhere
  checks the session again; signing in or out clears the cache.
- **Types generated from `api/openapi.yaml`**; CI fails when they are stale.
- One `apiFetch` turns Problem Details into an `ApiError`. An answer that is
  not a problem document is never shown to the user.
- **Components written by hand with Tailwind** and the native `<dialog>`.
  Icons from lucide-react.
- The protected layout asks `GET /me` and hides what a role cannot do. This is
  comfort only: **the API enforces every rule**.
- Extracted fields, answers and excerpts are rendered as **plain text** (ADR 0025).
- Tests: Vitest and Testing Library with a fake API (MSW); Playwright for one
  journey against the real stack with the fake AI, using the installed Chrome.

## Alternatives considered

- **Server components that call the API:** faster first paint, but the session
  cookie would have to be forwarded and errors handled in two places.
- **A component library:** faster to build, more code we do not understand.

## Consequences

- A visitor without a session sees a loading state before the redirect.
- Filters live in the URL; the answer to a question is lost when leaving the page.
- The end-to-end tests run only in Chrome: one journey on a desktop screen and
  one check of the documents page on a phone-sized screen.
