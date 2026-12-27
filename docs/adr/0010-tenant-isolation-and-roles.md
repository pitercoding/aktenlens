# 0010. Tenant isolation: the tenant comes from the session, never from the request

Status: accepted

## Context

Every record belongs to a tenant, and a user of tenant A must never read,
change or delete anything of tenant B. The classic failure is trusting a
tenant ID sent by the client (an IDOR).

## Decision

- The request has **no tenant parameter**. The tenant comes from the session:
  `RequireAuth` loads user, tenant and role from the database and puts them in
  the request context (`auth.AccountFrom`).
- Every query on tenant data takes `tenant_id` (for example
  `ListMembersByTenant`). Handlers pass `account.TenantID` and nothing else.
- Roles are `owner > admin > member` (`tenant.Role`). `RequireRole` runs after
  `RequireAuth`: no session is 401, a role that is too low is 403.
- The role is read from the database on every request, so a demotion applies
  on the next request.
- Everything fails closed: an unknown role never passes `AtLeast`, a handler
  without an account in the context answers 401, and a role that is not valid
  in the database is a server error, not a login.
- Tests prove it: a user cannot choose another tenant through the query string
  (`tenant_id`, `tenantId`) or headers (`X-Tenant-ID`, `Tenant-ID`), two
  tenants never see each other, and a demoted admin loses access at once.

## Alternatives considered

- **Accept `tenant_id` in the URL and check it:** works, but every handler must
  remember the check, and one miss is a breach.
- **Put the role in the session:** saves a join, but a role change would not
  apply until the session ends.
- **PostgreSQL Row Level Security now:** a good second barrier, left for
  later. Today the barrier is the query signature plus tests.

## Consequences

- Isolation does not depend on each handler remembering a check.
- From phase 2, resources found by ID (`/documents/{id}`) answer **404**, not
  403, for another tenant's data, so the API does not confirm that the ID
  exists.
- The isolation tests use a fixture with two tenants and four people. It will
  be reused for documents.
