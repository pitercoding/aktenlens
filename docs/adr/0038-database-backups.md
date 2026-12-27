# 0038. Back up the database by hand and test the restore

Status: accepted.

## Context

The database is on a free Neon plan, which keeps only a short history. A copy
that we control protects against a bad migration, a wrong `DELETE` or the loss of
the account. The project has test data only.

## Decision

- `deploy/backup.sh` runs `pg_dump` (custom format) from the same Docker image as
  the database, and writes to `backups/`, which Git ignores.
- The connection string comes from the environment, never from an argument or a
  file in the repository.
- `deploy/restore-test.sh` restores a dump into a throwaway container without a
  network and prints the rows of each table.
- Backups are made by hand, before a risky change.

## Alternatives considered

- **A scheduled job in GitHub Actions:** the dump holds e-mails, password hashes
  and document text, and the artifacts of a public repository can be downloaded
  by others. It needs encryption and a private place to keep the files.
- **Only Neon's history:** nothing to build, but it is short and lives in the
  same account.

## Consequences

- There is no automatic backup: what changed since the last one can be lost.
- The files of the documents in R2 are not backed up. A restored database may
  point to files that no longer exist.
- The dump is not encrypted. Whoever makes it must keep it safe and delete it
  when it is no longer needed.
