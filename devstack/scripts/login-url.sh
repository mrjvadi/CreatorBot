#!/usr/bin/env bash
# Print a one-time login link for the web panel (devstack only).
#
# The panel logs people in with Telegram's Login Widget, which cannot run on
# 127.0.0.1. What the widget does in the end is redirect to /auth/telegram with
# fields signed by HMAC-SHA256(SHA256(hub bot token), data-check-string)
# (https://core.telegram.org/widgets/login#checking-authorization). The hub bot
# here is fake and its token is in .env, so this script signs the same fields
# itself. It changes nothing in the panel; the link expires like a real login.
#
#   scripts/login-url.sh                 # the e2e user, who is also an operator
#   scripts/login-url.sh 900000002 Ali   # someone else
source "$(dirname "$0")/common.sh"
[ -f "$ENV_FILE" ] || { echo "no .env; run scripts/up.sh first" >&2; exit 1; }

ID="${1:-900000001}"
NAME="${2:-Devstack}"
PORT="$(get_kv PANEL_PORT)"; PORT="${PORT:-58090}"

HUB_BOT_TOKEN="$(get_kv HUB_BOT_TOKEN)" python3 - "$ID" "$NAME" "$PORT" <<'EOF'
import hashlib, hmac, os, sys, time, urllib.parse
uid, name, port = sys.argv[1], sys.argv[2], sys.argv[3]
fields = {"id": uid, "first_name": name, "username": "devstack_" + uid, "auth_date": str(int(time.time()))}
check = "\n".join(f"{k}={fields[k]}" for k in sorted(fields))
secret = hashlib.sha256(os.environ["HUB_BOT_TOKEN"].encode()).digest()
fields["hash"] = hmac.new(secret, check.encode(), hashlib.sha256).hexdigest()
fields["next"] = "/"
print(f"http://127.0.0.1:{port}/auth/telegram?" + urllib.parse.urlencode(fields))
EOF
