#!/usr/bin/env bash
# Smoke test of the frontend image: starts it and checks what only a real
# container shows. Usage: deploy/smoke-frontend.sh <image>
set -euo pipefail

image="$1"
name="aktenlens-frontend-smoke"
port=3999

cleanup() { docker rm -f "$name" >/dev/null 2>&1 || true; }
trap cleanup EXIT
cleanup

docker run -d --name "$name" -p "127.0.0.1:$port:3000" "$image" >/dev/null

# The server needs a moment to start.
for _ in $(seq 1 30); do
  curl -fs "http://127.0.0.1:$port/" >/dev/null 2>&1 && break
  sleep 1
done

check() {
  if "${@:2}" >/dev/null 2>&1; then
    echo "ok   $1"
  else
    echo "FAIL $1"
    docker logs "$name" | tail -20
    exit 1
  fi
}

page() { curl -fs "http://127.0.0.1:$port$1"; }
has_header() { curl -fsI "http://127.0.0.1:$port/" | grep -qi "^$1:"; }
is_pdf() { [[ "$(page /samples/invoice.pdf | head -c 5)" == "%PDF-" ]]; }
not_root() { [[ "$(docker exec "$name" id -u)" != "0" ]]; }
# The scripts and styles are copied apart from the server: easy to forget.
has_assets() { page "$(page /login | grep -o '/_next/static/[^"]*\.js' | head -1)"; }
no_env_file() { ! docker exec "$name" sh -c 'ls -a /app | grep -q "^\.env"'; }

check "home page answers" page /
check "sign-in page answers" page /login
check "scripts are served" has_assets
check "sample files are served" is_pdf
check "security headers are set" has_header Content-Security-Policy
check "does not run as root" not_root
check "no .env file inside" no_env_file
