# shellcheck shell=bash
# Shared by the scripts. Source it; do not run it.
set -euo pipefail

DEV="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ROOT="$(cd "$DEV/.." && pwd)"
ENV_FILE="$DEV/.env"
DC=(docker compose -f "$DEV/docker-compose.yml" --env-file "$ENV_FILE")
PSQL=(docker exec -i devstack-postgres psql -U postgres -v ON_ERROR_STOP=1 -q)

# Never inherit a stale shell environment into the stack or the driver.
unset POSTGRES_DSN NATS_URL SERVICE_HMAC_SECRET SETTINGS_KEY DOCKER_HOST 2>/dev/null || true

# set_kv KEY VALUE: set or replace KEY in .env (mode 600).
set_kv() {
  touch "$ENV_FILE"; chmod 600 "$ENV_FILE"
  if grep -q "^$1=" "$ENV_FILE"; then
    local tmp; tmp="$(mktemp)"; chmod 600 "$tmp"
    grep -v "^$1=" "$ENV_FILE" >"$tmp"; echo "$1=$2" >>"$tmp"; mv "$tmp" "$ENV_FILE"
  else
    echo "$1=$2" >>"$ENV_FILE"
  fi
}
get_kv() { grep "^$1=" "$ENV_FILE" 2>/dev/null | head -1 | cut -d= -f2- || true; }
