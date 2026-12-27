#!/usr/bin/env bash
# Restores a dump into a throwaway PostgreSQL and prints what came back. A
# backup that was never restored is only a hope.
#
#   bash deploy/restore-test.sh backups/aktenlens-<time>.dump
set -euo pipefail

file="${1:?usage: restore-test.sh <dump file>}"
[ -r "$file" ] || { echo "cannot read $file" >&2; exit 1; }

name="aktenlens-restore-test-$$"
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT

# No port is published and the container has no network: nothing can reach it.
docker run -d --name "$name" --network none -e POSTGRES_HOST_AUTH_METHOD=trust \
  pgvector/pgvector:pg16 >/dev/null
# Over TCP, because the first start of the image runs a temporary server that
# only listens on the socket.
until docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres; do sleep 1; done

docker exec -i "$name" pg_restore -U postgres -d postgres --no-owner --exit-on-error <"$file"

query() {
  docker exec "$name" psql -U postgres -d postgres -At -F ' ' -v ON_ERROR_STOP=1 -c "$1"
}

version="$(query 'SELECT max(version_id) FROM goose_db_version WHERE is_applied')"
[ -n "$version" ] || { echo "the dump has no applied migration" >&2; exit 1; }

echo "Restored. Schema version $version. Rows per table:"
query "SELECT table_name,
         (xpath('/row/c/text()', query_to_xml(format('SELECT count(*) AS c FROM public.%I', table_name), false, true, '')))[1]::text
       FROM information_schema.tables
       WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
       ORDER BY table_name"
