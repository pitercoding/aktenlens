# 0005. Deploy for free with Neon and Render

Status: accepted

## Context

Aktenlens is a portfolio project with test data only and no real users.
The deploy should cost nothing, still use HTTPS and be fully automated.

## Decision

- **Database:** Neon (PostgreSQL 16, Frankfurt region). Use the direct
  connection string with `sslmode=require`.
- **API:** Render free web service, created from an existing container image
  (`ghcr.io/pitercoding/aktenlens-api`). Render provides HTTPS on
  `*.onrender.com`.
- **Pipeline** (`deploy.yml`, on merge to `main`): publish the image to GHCR,
  run the goose migrations against Neon, call the Render deploy hook, then
  run a smoke test.
- **Migrations run in GitHub Actions**, because Render's pre-deploy command
  is a paid feature.
- Render's health check path is `/healthz`, not `/readyz`: a cold Neon
  database can take longer than the 2 s `/readyz` timeout to wake up.
- Secrets (`NEON_DATABASE_URL`, `RENDER_DEPLOY_HOOK_URL`) live in GitHub
  Secrets and in Render, never in the repository.

## Alternatives considered

- **VPS (Hetzner) or Oracle Cloud free tier:** more control, but more
  maintenance (SSH, updates), and Hetzner is not free.
- **Google Cloud Run:** good fit for containers, but needs a billing account.

## Consequences

- Cost is zero.
- The free Render service sleeps after 15 minutes without traffic, so the
  first request can take about a minute. Acceptable for a demo.
- Render has no free background worker. How the worker runs is decided in
  [ADR 0019](0019-embedded-worker-and-debian-image.md).
- The ephemeral disk means production storage must be object storage
  (Cloudflare R2), not local files.
- Rollback is manual: redeploy a previous image tag.
