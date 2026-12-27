# 0008. Hash passwords with argon2id in the PHC string format

Status: accepted

## Context

Passwords must never be stored in a recoverable form. A hash for passwords has
to be slow on purpose, and the cost must be raisable later without locking
users out. The API runs on a small free instance, so memory matters.

## Decision

- **argon2id** (`golang.org/x/crypto/argon2`) with 19 MiB of memory, 2 passes
  and 1 thread (the OWASP minimum), a 16-byte random salt and a 32-byte key.
- The stored value is a self-describing PHC string:
  `$argon2id$v=19$m=19456,t=2,p=1$<salt>$<key>`.
- Verification reads the parameters **from the stored hash**, not from the
  current constants, and compares in constant time.
- A malformed hash is an error, never a panic: `argon2.IDKey` panics on zero
  passes or zero threads, so the parser rejects those, memory above 256 MiB,
  bad base64 and a key that is not 32 bytes.
- Password policy: 12 to 128 characters, counted in characters, not bytes.
  No composition rules. The upper limit stops huge inputs from burning CPU.
- Login for an unknown e-mail verifies against a dummy hash with the same
  parameters, so the response time does not reveal which e-mails exist.

## Alternatives considered

- **bcrypt:** widely known, but it truncates at 72 bytes and uses almost no
  memory, so it resists GPUs less well.
- **scrypt:** memory-hard too, but argon2id is the current first choice of
  OWASP.
- **Heavier parameters:** safer on paper, but every login in progress holds
  that much RAM on a 512 MB instance.

## Consequences

- Each login or sign-up uses about 19 MiB for a few tens of milliseconds. The
  rate limits (ADR 0011) bound how many can run at once.
- Raising the cost later is safe: old hashes keep verifying with their own
  parameters.
- A `NeedsRehash` check (upgrade old hashes at login) is not written yet.
