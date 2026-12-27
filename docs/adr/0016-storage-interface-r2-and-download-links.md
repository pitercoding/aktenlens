# 0016. Storage interface, Cloudflare R2 and download links

Status: accepted

## Context

Uploaded files must outlive a deploy, and the free host's disk is ephemeral. The
code must run without internet in development and in tests. Files must be
downloadable without sending 10 MiB through a 512 MB server.

## Decision

- **A small interface:** `Storage` with `Put`, `Open` and `Delete`. Keys are
  validated as `<uuid>/<uuid>` by every method (no path traversal, no user text
  in a path). `Delete` of a missing key is not an error, so retries are safe.
- **One contract, three implementations:** `Memory` (tests), `Local` (a folder,
  built on `os.Root`, with atomic writes) and `R2`. All of them pass the same
  suite in `storage/storagetest`.
- **R2 with `minio-go`,** an S3 client. The bucket is in the **EU jurisdiction**
  (it cannot be changed later) and the API key is limited to that bucket with
  object read and write permission.
- **`STORAGE_DRIVER` chooses the implementation.** Empty means documents are
  off: the routes are not registered and answer `404`. `local` is for
  development. `r2` needs `R2_ENDPOINT`, `R2_BUCKET`, `R2_ACCESS_KEY_ID` and
  `R2_SECRET_ACCESS_KEY`. A missing or invalid value stops the API at startup, and
  the message names only the variable. The secret key is never put in an error or
  a log.
- **Downloads use signed links.** `GET /api/v1/documents/{id}/download` checks
  the tenant, then answers JSON with a link that lives 2 minutes. The browser
  downloads from R2 directly. The link forces `Content-Type: application/pdf` and
  `Content-Disposition: attachment` (the name is encoded as RFC 6266), and these
  headers are part of the signature. Only storages that implement the optional
  `Presigner` interface can do this; with `local` the endpoint answers `501`.
- **Tests use Adobe S3Mock** in a Docker container (`adobe/s3mock`, pinned
  version) through Testcontainers.

## Alternatives considered

- **MinIO in the tests:** the plan, until MinIO stopped publishing public Docker
  images (pulls were denied from Docker Hub and quay.io in December 2026).
- **`aws-sdk-go-v2`:** the official client, but much heavier than needed.
- **Streaming the file through the API:** uses the server's memory and bandwidth
  and needs the long deadlines in both directions.
- **A `302` redirect to the link:** a front end on another origin would need CORS
  on the bucket to follow it. JSON works with a plain `window.location`.
- **A public bucket:** anyone with a guessed URL could read other tenants' files.

## Consequences

- The link needs no login, so it is a credential for 2 minutes. It is never
  cached (`Cache-Control: no-store`) and the audit log does not record downloads
  yet.
- S3Mock ignores the link expiry and the signature, so those two were proven once
  by hand against the real bucket (tampered link `403`, expired link `403`).
- R2 requires a payment method to be activated. The free allowance is 10 GB and
  1 million writes per month. There is no automatic spending cap, so a budget
  alert was created. A per-tenant limit came later
  ([ADR 0037](0037-upload-limits.md)).
- The same code runs on any S3-compatible service by changing the environment
  variables.
