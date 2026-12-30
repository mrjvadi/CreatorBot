#!/usr/bin/env bash
# Run the end-to-end purchase driver against the running stack.
source "$(dirname "$0")/common.sh"
cd "$DEV"
CGO_ENABLED=0 go build -o bin/e2e ./cmd/e2e
export SERVICE_HMAC_SECRET="$(get_kv SERVICE_HMAC_SECRET)"
export ARTIFACT_REF="$(get_kv ARTIFACT_REF)"
export WEBPROBE_REF="$(get_kv WEBPROBE_REF)"
export FAKETON_URL="http://127.0.0.1:$(get_kv FAKETON_PORT)"
export ZONE_FILE="$DEV/dns/zone.json"
export CREATOR_DSN="postgres://postgres:$(get_kv PG_PASSWORD)@127.0.0.1:$(get_kv PG_PORT)/creator?sslmode=disable"
# The e2e role (dev only) is this driver's identity; step 9 also loads the
# product role. Values are never printed.
set -a; . "$DEV/nats-auth/env/e2e.env"; set +a
export PRODUCT_ENV_FILE="$DEV/nats-auth/env/product.env"
export NATS_URL="nats://127.0.0.1:$(get_kv NATS_PORT)"
exec "$DEV/bin/e2e" "$@"
