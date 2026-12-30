#!/usr/bin/env bash
# For an edge that shares its server with 3x-ui. 3x-ui renews its IP certificate
# at minute 19 of every hour and needs port 80 for it, which edgenode holds.
# Cron runs this at minute 18: only when the certificate is due, edgenode steps
# aside until it is renewed, two and a half minutes at most. Nothing of 3x-ui is changed.
#   /etc/cron.d/edgenode-port80:  18 * * * * root /usr/local/sbin/edgenode-yield-port80
set -euo pipefail
STATE=/root/cert/ip/.xui-ip-ssl/current/acme
NAME=cb-edgenode
next() { sed -n "s/^Le_NextRenewTime='\{0,1\}\([0-9]*\).*/\1/p" "$STATE"/*_ecc/*.conf 2>/dev/null | sort -n | head -1; }

due="$(next || true)"
[[ "$due" =~ ^[0-9]+$ ]] || exit 0
[ "$due" -le "$(($(date +%s) + 120))" ] || { [ "${1:-}" != --show ] || echo "not due before $(date -ud "@$due")"; exit 0; }
[ "$(docker inspect -f '{{.State.Running}}' "$NAME" 2>/dev/null)" = true ] || exit 0

trap 'docker start "$NAME" >/dev/null; logger -t edgenode "port 80 is ours again"' EXIT
docker stop -t 10 "$NAME" >/dev/null
logger -t edgenode "left port 80 for the 3x-ui certificate"
for _ in $(seq 28); do
	sleep 5
	[ "$(next || true)" = "$due" ] || break
done
