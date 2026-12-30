#!/usr/bin/env bash
# Provision an uploader on agentd directly (no creator). Diagnostic only.
source "$(dirname "$0")/common.sh"
cd "$DEV"
CGO_ENABLED=0 go build -o bin/probe ./cmd/probe
export SERVICE_HMAC_SECRET="$(get_kv SERVICE_HMAC_SECRET)" ARTIFACT_REF="$(get_kv ARTIFACT_REF)"
# The probe plays creator (the only role allowed to command agents).
set -a; . "$DEV/nats-auth/env/creator.env"; set +a
export NATS_URL="nats://127.0.0.1:$(get_kv NATS_PORT)"
exec "$DEV/bin/probe" "$@"
