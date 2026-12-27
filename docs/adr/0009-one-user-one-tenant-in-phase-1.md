# 0009. One user belongs to one tenant in phase 1

Status: accepted

## Context

The data model has `memberships (user_id, tenant_id, role)`, which allows a
user to belong to several tenants. Supporting that needs a way to pick the
active tenant, plus invitations. Phase 1 is only about sign-up, sign-in,
roles and isolation.

## Decision

- Sign-up creates a tenant, its first user and an `owner` membership in one
  transaction.
- The tenant of a request is the user's membership, found when the session is
  read (ordered by `created_at`, first row).
- The schema stays open: the primary key is `(user_id, tenant_id)`, and the
  role is `TEXT` with a CHECK, not an `ENUM`, so the list of roles is easy to
  change.
- Out of phase 1: invitations (`POST /invitations`), switching tenants and
  removing members.

## Alternatives considered

- **Strict one-to-one in the schema** (a unique `user_id`): simpler, but a
  later change to many tenants would need a migration of live data.
- **Store the active tenant in the session now:** needed only once a user can
  have several tenants.

## Consequences

- Phase 1 stays small and fully tested.
- Later, owners and admins could add members to their own tenant
  ([ADR 0032](0032-members-are-added-with-an-initial-password.md)). A user still
  belongs to one tenant.
- When users may join several tenants, `sessions` needs an active `tenant_id`
  and the principal query must use it instead of "the first membership".
