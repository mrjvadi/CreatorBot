#!/usr/bin/env bash
# The version-upgrade path end to end (agentmanager/UPGRADE.md): rollout with a
# migration, rollback from three kinds of broken image, agentd killed mid-upgrade,
# manual rollback, a failing migration, rename through docker-socket-proxy.
# Needs scripts/up.sh (and, once, scripts/e2e.sh). Re-runnable; takes ~8-10 minutes.
#   scripts/e2e-upgrade.sh
source "$(dirname "$0")/common.sh"
cd "$DEV"
"$DEV/scripts/upgrade-images.sh" >/dev/null
CGO_ENABLED=0 go build -o bin/e2eupgrade ./cmd/e2eupgrade
export SERVICE_HMAC_SECRET="$(get_kv SERVICE_HMAC_SECRET)"
export ARTIFACT_REF="$(get_kv ARTIFACT_REF)" NEXT_REF="$(get_kv NEXT_REF)" BADMIG_REF="$(get_kv BADMIG_REF)"
export PROBE_EXIT78_REF="$(get_kv PROBE_EXIT78_REF)" PROBE_NEVER_REF="$(get_kv PROBE_NEVER_REF)" PROBE_DIE_REF="$(get_kv PROBE_DIE_REF)"
export CREATOR_DSN="postgres://postgres:$(get_kv PG_PASSWORD)@127.0.0.1:$(get_kv PG_PORT)/creator?sslmode=disable"
export UPLOADER_DSN="postgres://postgres:$(get_kv PG_PASSWORD)@127.0.0.1:$(get_kv PG_PORT)/uploader?sslmode=disable"
set -a; . "$DEV/nats-auth/env/e2e.env"; set +a
export NATS_URL="nats://127.0.0.1:$(get_kv NATS_PORT)"
exec "$DEV/bin/e2eupgrade" "$@"
