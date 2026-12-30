#!/usr/bin/env bash
# Point the three platform bots at the REAL Telegram (opt-in), or back at faketg.
#
#   scripts/realtg.sh up     # recreate walletbot, creatorbot, adsbot, creatord, adsd on real tokens
#   scripts/realtg.sh down   # recreate them on the fake setup again
#
# The tokens are read from $REALTG_TOKENS (default ~/.tgagent-trial/bots.env,
# mode 0600; keys WALLETBOT_TOKEN, CREATORBOT_TOKEN, ADSBOT_TOKEN). They go to
# docker compose through the environment as REAL_*_TOKEN and are never printed,
# logged, or written under this tree. Run scripts/up.sh first.
source "$(dirname "$0")/common.sh"
cd "$DEV"
TOKENS="${REALTG_TOKENS:-$HOME/.tgagent-trial/bots.env}"
SVCS=(walletbot creatorbot adsbot creatord adsd agentd)
OVER=(docker compose -f "$DEV/docker-compose.yml" -f "$DEV/docker-compose.realtg.yml" --env-file "$ENV_FILE")

case "${1:-}" in
up)
  [ -f "$TOKENS" ] || { echo "no token file at $TOKENS" >&2; exit 1; }
  [ "$(stat -c %a "$TOKENS")" = 600 ] || { echo "$TOKENS must be mode 600" >&2; exit 1; }
  for k in WALLETBOT_TOKEN CREATORBOT_TOKEN ADSBOT_TOKEN; do
    grep -q "^$k=." "$TOKENS" || { echo "$TOKENS lacks $k" >&2; exit 1; }
  done
  # read without echoing; export under names the fake path never uses
  REAL_WALLETBOT_TOKEN="$(grep '^WALLETBOT_TOKEN=' "$TOKENS" | head -1 | cut -d= -f2-)"
  REAL_CREATORBOT_TOKEN="$(grep '^CREATORBOT_TOKEN=' "$TOKENS" | head -1 | cut -d= -f2-)"
  REAL_ADSBOT_TOKEN="$(grep '^ADSBOT_TOKEN=' "$TOKENS" | head -1 | cut -d= -f2-)"
  export REAL_WALLETBOT_TOKEN REAL_CREATORBOT_TOKEN REAL_ADSBOT_TOKEN
  # Products agentd starts from now on talk to the real Bot API: same env files,
  # only TELEGRAM_API_BASE changed (docker-compose.realtg.yml mounts env-realtg/).
  mkdir -p "$DEV/env-realtg"; chmod 700 "$DEV/env-realtg"
  for f in "$DEV"/env/*.env; do
    sed 's#^TELEGRAM_API_BASE=.*#TELEGRAM_API_BASE=https://api.telegram.org#' "$f" >"$DEV/env-realtg/$(basename "$f")"
  done
  chmod 600 "$DEV"/env-realtg/*.env
  "${OVER[@]}" up -d --force-recreate --no-deps "${SVCS[@]}" 2>&1 | grep -v "^$" | tail -8

  # Does Telegram accept each token? Asked from a throwaway container on the
  # stack's network (the service images have no shell); the token goes in by
  # environment, only the bot's username is printed.
  for pair in "WALLETBOT:$REAL_WALLETBOT_TOKEN" "CREATORBOT:$REAL_CREATORBOT_TOKEN" "ADSBOT:$REAL_ADSBOT_TOKEN"; do
    name="${pair%%:*}"; tok="${pair#*:}"
    out="$(docker run --rm --network platform-products --memory 32m --cpus 0.2 -e T="$tok" --entrypoint sh postgres:16-alpine \
      -c 'wget -q -T 10 -O- "https://api.telegram.org/bot$T/getMe"' 2>/dev/null || true)"
    echo "  $name getMe: $(printf '%s' "$out" | grep -o '"username":"[^"]*"' || echo FAILED)"
  done
  unset REAL_WALLETBOT_TOKEN REAL_CREATORBOT_TOKEN REAL_ADSBOT_TOKEN tok pair out
  sleep 8
  for s in walletbot creatorbot adsbot; do
    echo "  $s log:"; docker logs "devstack-$s" 2>&1 | grep -E '"msg":"(bot started|getUpdates failed|telegram rejected)|rejected the token|stopped' | tail -3 | sed 's/^/    /'
  done
  ;;
down)
  # the fake tokens come back from .env; nothing else changes
  docker compose -f "$DEV/docker-compose.yml" --env-file "$ENV_FILE" up -d --force-recreate --no-deps "${SVCS[@]}" 2>&1 | grep -v "^$" | tail -8
  ;;
*) echo "usage: $0 up|down" >&2; exit 2 ;;
esac
