# 0017. Document access rules, delete order and audit log

Status: accepted

## Context

Documents belong to a tenant and may be personal data. Members of a tenant can
see each other's documents, but a member must not remove a colleague's work.
Tenants must never learn that another tenant's documents exist (see ADR 0010).

## Decision

- **The tenant always comes from the session.** Every document query filters by
  `tenant_id`, in the SQL itself and not in a later `if`.
- **One `404` for every "no".** A document that does not exist, one that belongs to
  another tenant and an id that is not a UUID answer the same `404` body. A `403`
  appears only for a document of the caller's own tenant.
- **Roles:**
  - any member uploads, reads, lists and downloads;
  - a `member` deletes only the documents they uploaded;
  - an `admin` or the `owner` deletes any document of the tenant;
  - an unknown role can do nothing, not even delete its own upload (fail closed).
- **Delete order: row first, then file.** The row and its audit entry go in one
  transaction. Then the file is removed. If removing the file fails, the key is
  logged and the request still answers `204`: for the user the document is gone,
  and an orphan file is harmless. A concurrent delete of the same document
  becomes a `404`.
- **Audit log.** `audit_log` is append-only. It stores the tenant, the user, an
  action (`document.upload`, `document.delete`), the document id and the time:
  ids only, never the file name. The action has a format `CHECK`. The document id
  has no foreign key, so the history survives the delete.
- **Reading is for the whole tenant.** Everything that shows a document returns
  the same seven fields: `id`, `filename`, `size_bytes`, `sha256`, `status`,
  `uploaded_by`, `created_at`. The storage key and the tenant id are never shown.

## Alternatives considered

- **`403` for a document of another tenant:** it confirms the document exists.
- **Per-document permissions (ACLs):** more than a one-tenant, three-role product
  needs now.
- **Soft delete:** keeps personal data after the user asked to remove it.
- **File first, then row, on delete:** a failure would leave a row whose file is
  gone, a broken document.

## Consequences

- Downloads are not in the audit log yet. They can be added with the same table.
- A member can list the whole tenant's documents. If that changes, the list query
  gets a filter, not a new model.
- Because the file is removed after the commit, a crash in between leaves an
  orphan file. It is listed in the same cleanup as upload orphans (ADR 0015).
