#!/usr/bin/env bash
# Dumps a PostgreSQL database to backups/aktenlens-<UTC time>.dump.
#
#   BACKUP_DATABASE_URL    what to dump (required). A secret: pass it through the
#                          environment, never as an argument or in a file.
#   BACKUP_DIR             where to write (default: backups/, ignored by Git).
#   BACKUP_DOCKER_NETWORK  Docker network of the database, only for a local one.
#
# pg_dump runs from the image of the database, so nothing has to be installed.
# The files of the documents (R2) are not part of the dump.
set -euo pipefail

: "${BACKUP_DATABASE_URL:?set it to the database to dump}"
dir="${BACKUP_DIR:-$(dirname "$0")/../backups}"

# The dump holds personal data: only its owner may read it.
umask 077
mkdir -p "$dir"
file="$dir/aktenlens-$(date -u +%Y%m%d-%H%M%S).dump"

# A half-written dump is never left under the final name.
trap 'rm -f "$file.part"' EXIT

args=(--rm -e BACKUP_DATABASE_URL)
if [ -n "${BACKUP_DOCKER_NETWORK:-}" ]; then
  args+=(--network "$BACKUP_DOCKER_NETWORK")
fi

# The single quotes are on purpose: the shell inside the container expands the
# URL, so it is not in the command line of this machine.
docker run "${args[@]}" pgvector/pgvector:pg16 \
  sh -c 'pg_dump --format=custom --no-owner --no-acl "$BACKUP_DATABASE_URL"' >"$file.part"

mv "$file.part" "$file"
echo "Backup written to $file"
