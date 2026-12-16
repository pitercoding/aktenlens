-- The history is append-only: there is no query to update or delete entries.
-- It holds only ids and an action name, never personal data.
-- user_id may be NULL for actions done by the system.
-- name: CreateAuditEntry :exec
INSERT INTO audit_log (tenant_id, user_id, action, target_id)
VALUES (
        sqlc.arg(tenant_id),
        sqlc.narg(user_id),
        sqlc.arg(action),
        sqlc.narg(target_id)
    );
