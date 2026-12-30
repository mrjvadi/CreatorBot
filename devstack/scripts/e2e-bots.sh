#!/usr/bin/env bash
# The three Telegram bots (walletbot, creatorbot, adsbot) end to end: a user at
# a fake Telegram (faketg), the real stack behind it. Run scripts/up.sh and
# scripts/e2e.sh first (e2e.sh seeds the catalog and proves the infrastructure).
#   scripts/e2e-bots.sh [-only wallet,creator,ads,nats]
source "$(dirname "$0")/common.sh"
cd "$DEV"
CGO_ENABLED=0 go build -o bin/e2ebots ./cmd/e2ebots
export SERVICE_HMAC_SECRET="$(get_kv SERVICE_HMAC_SECRET)"
export TON_DEPOSIT_ADDRESS="$(get_kv TON_DEPOSIT_ADDRESS)"
export HUB_BOT_TOKEN="$(get_kv HUB_BOT_TOKEN)"
export FAKETON_URL="http://127.0.0.1:$(get_kv FAKETON_PORT)"
export FAKETG_URL="http://127.0.0.1:$(get_kv FAKETG_PORT)"
export PANEL_URL="http://127.0.0.1:$(get_kv PANEL_PORT)"
export CREATOR_DSN="postgres://postgres:$(get_kv PG_PASSWORD)@127.0.0.1:$(get_kv PG_PORT)/creator?sslmode=disable"
export ADS_DSN="postgres://postgres:$(get_kv PG_PASSWORD)@127.0.0.1:$(get_kv PG_PORT)/ads?sslmode=disable"
export WALLETBOT_TOKEN="$(get_kv WALLETBOT_TOKEN)" CREATORBOT_TOKEN="$(get_kv CREATORBOT_TOKEN)" ADSBOT_TOKEN="$(get_kv ADSBOT_TOKEN)"
# The e2e role plays panel + ads. The bot roles' own env files are read by the
# NATS negative checks only; seeds are never printed.
set -a; . "$DEV/nats-auth/env/e2e.env"; set +a
export NATS_ENV_DIR="$DEV/nats-auth/env"
export NATS_URL="nats://127.0.0.1:$(get_kv NATS_PORT)"
exec "$DEV/bin/e2ebots" "$@"
