# 0032. Members are added by an owner or admin, with an initial password

Status: accepted

## Context

Roles existed (ADR 0010), but there was no way to have a second person in a
company. There is no e-mail service, so there are no invitations.

## Decision

- **`POST /api/v1/members`** creates a user inside the caller's tenant, which
  comes from the session. The person who adds them hands over the password.
- An owner adds an `admin` or a `member`; an admin adds only a `member`;
  nobody adds a second owner.
- At most **50 members** per tenant (the tenant row is locked while counting)
  and 20 additions per hour per user. The audit log records ids only.
- The list is paged with a keyset cursor, 10 per page (ADR 0018).

## Alternatives considered

- **E-mail invitation:** the right way, but needs an e-mail provider.
- **A shared demo account:** easy for visitors, but they would see each other's
  files and share the AI budget.

## Consequences

- A `409` tells that an e-mail has an account, even in another tenant: the same
  trade-off as sign-up.
- The initial password is known by two people, and there is no way yet to
  change or reset it, or to remove a member.
