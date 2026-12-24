-- name: CreateMembership :exec
INSERT INTO memberships (user_id, tenant_id, role)
VALUES (
        sqlc.arg(user_id),
        sqlc.arg(tenant_id),
        sqlc.arg(role)
    );
-- Tenant-scoped: always filtered by tenant_id. Oldest member first. The cursor
-- (after_created_at, after_id) is the last row of the previous page.
-- Columns are listed on purpose, so password_hash can never leak from here.
-- name: ListMembersByTenant :many
SELECT u.id AS user_id,
    u.email,
    m.role,
    m.created_at AS joined_at
FROM memberships m
    JOIN users u ON u.id = m.user_id
WHERE m.tenant_id = sqlc.arg(tenant_id)
    AND (
        sqlc.narg(after_created_at)::timestamptz IS NULL
        OR (m.created_at, u.id) > (
            sqlc.narg(after_created_at)::timestamptz,
            sqlc.narg(after_id)::uuid
        )
    )
ORDER BY m.created_at,
    u.id
LIMIT sqlc.arg(row_limit);
-- Locks the tenant row until the transaction ends, so two "add member"
-- requests of one tenant run one after the other and the count stays true.
-- NO KEY UPDATE does not block inserts that only point to the tenant.
-- name: LockTenant :one
SELECT id
FROM tenants
WHERE id = sqlc.arg(tenant_id) FOR NO KEY UPDATE;
-- name: CountMembers :one
SELECT count(*)
FROM memberships
WHERE tenant_id = sqlc.arg(tenant_id);
-- name: AddMembership :one
INSERT INTO memberships (user_id, tenant_id, role)
VALUES (
        sqlc.arg(user_id),
        sqlc.arg(tenant_id),
        sqlc.arg(role)
    )
RETURNING created_at;
