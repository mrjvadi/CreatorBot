#!/usr/bin/env bash
# Tear the stack down: compose (with volumes), product instances, data dir.
source "$(dirname "$0")/common.sh"
[ -f "$ENV_FILE" ] || { echo "no .env; nothing to do"; exit 0; }
DATA_ROOT="$(get_kv DATA_ROOT)"
# compose interpolates every variable, even to remove things: an .env written
# before a variable existed must not stop the teardown.
for v in WALLETBOT_TOKEN CREATORBOT_TOKEN ADSBOT_TOKEN TON_DEPOSIT_ADDRESS; do
  [ -n "$(get_kv $v)" ] || export "$v=unset"
done

# Only instances agentd created for this stack: labelled and named inst-*.
ids="$(docker ps -aq --filter label=platform.managed=true --filter name='^inst-')"
[ -z "$ids" ] || docker rm -f $ids >/dev/null

"${DC[@]}" down -v --remove-orphans

# Instance data is chowned to the product user; remove it from a container.
if [ -n "$DATA_ROOT" ] && [ -d "$DATA_ROOT" ]; then
  docker run --rm --memory 32m --cpus 0.2 -v "$DATA_ROOT:/d" --entrypoint sh postgres:16-alpine -c 'rm -rf /d/* /d/.[!.]*' || true
  rmdir "$DATA_ROOT" 2>/dev/null || true
fi
echo "down. .env, bin/ and env/ are kept (secrets stay stable across runs)."
