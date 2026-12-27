# 0006. Report the build version in /healthz and smoke-test every deploy

Status: accepted

## Context

After the Render deploy hook returns, the new version is not live yet.
The old version keeps answering `200` on `/healthz` and `/readyz`, so a plain
health check cannot tell whether the deploy really worked.

## Decision

- `/healthz` returns `{"status":"ok","version":"<commit>"}`.
- The version is set at build time with
  `-ldflags "-X main.version=<commit>"`. It defaults to `dev` locally.
- The Dockerfile takes a `VERSION` build argument, and `deploy.yml` passes
  the commit hash.
- A `smoke-test` job runs after the deploy. It waits until `/healthz`
  reports the new commit hash, then checks `/readyz` with retries.
- The endpoint is public: the repository is public and the commit hash is
  not sensitive.

## Alternatives considered

- **Separate `/version` endpoint:** cleaner separation, but one more route
  for the same information.
- **Protect the version behind authentication:** unnecessary for a public
  portfolio project.
- **No smoke test:** simplest, but a failed deploy would look like a success.

## Consequences

- The pipeline turns red if the new version never goes live.
- Anyone can see which commit is running in production.
- The first smoke-test attempts may log `'null'`, which is the old version
  still answering. This is expected.
