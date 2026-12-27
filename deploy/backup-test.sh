#!/usr/bin/env bash
# Test of backup.sh and restore-test.sh against a throwaway database with the
# real schema. Needs Docker and Go.
set -euo pipefail
cd "$(dirname "$0")/.."

name="aktenlens-backup-test-$$"
dir="$(mktemp -d)"
cleanup() {
  docker rm -f "$name" >/dev/null 2>&1 || true
  docker network rm "$name" >/dev/null 2>&1 || true
  rm -rf "$dir"
}
trap cleanup EXIT

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

docker network create "$name" >/dev/null
# "trust" is fine here: the port is on 127.0.0.1 only and the data is fake.
docker run -d --name "$name" --network "$name" -p 127.0.0.1::5432 \
  -e POSTGRES_HOST_AUTH_METHOD=trust pgvector/pgvector:pg16 >/dev/null
until docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres; do sleep 1; done

port="$(docker port "$name" 5432/tcp | head -n 1 | sed 's/.*://')"
(cd backend && go tool goose -dir db/migrations postgres \
  "postgres://postgres@127.0.0.1:$port/postgres?sslmode=disable" up >/dev/null 2>&1)
docker exec "$name" psql -q -U postgres -c "INSERT INTO tenants (name) VALUES ('First GmbH'), ('Second AG')"

export BACKUP_DIR="$dir"

# Without a URL there is nothing to back up.
if env -u BACKUP_DATABASE_URL bash deploy/backup.sh >/dev/null 2>&1; then
  fail "a backup without BACKUP_DATABASE_URL must be refused"
fi

# A backup that fails must not leave a file that looks like a backup.
if BACKUP_DATABASE_URL="postgres://postgres@$name:5432/missing" BACKUP_DOCKER_NETWORK="$name" \
  bash deploy/backup.sh >/dev/null 2>&1; then
  fail "a backup of a missing database must fail"
fi
[ -z "$(ls -A "$dir")" ] || fail "the failed backup left a file"

BACKUP_DATABASE_URL="postgres://postgres@$name:5432/postgres" BACKUP_DOCKER_NETWORK="$name" \
  bash deploy/backup.sh >/dev/null
files=("$dir"/*.dump)
[ -s "${files[0]}" ] || fail "no dump was written"

output="$(bash deploy/restore-test.sh "${files[0]}")" || fail "the restore failed: $output"
grep -Eq '^tenants +2$' <<<"$output" || fail "the two tenants are not in the restored database: $output"

# A damaged file must not pass as a good backup.
head -c 1000 "${files[0]}" >"$dir/broken.dump"
if bash deploy/restore-test.sh "$dir/broken.dump" >/dev/null 2>&1; then
  fail "a truncated dump must not restore"
fi

echo "PASS: backup and restore"
