#!/usr/bin/env bash
# Run as root on the edge, from a directory holding nginx.conf. Safe to repeat.
# The certificate needs port 80, so cb-edgenode steps aside for some seconds,
# now and at each renewal (about every 60 days); acme.sh starts it again.
set -euo pipefail
HOST=manhva.example.net
DIR=/opt/manhwa-proxy
NAME=manhwa-proxy
install -d -m 700 "$DIR" "$DIR/acme" "$DIR/certs"
install -m 644 nginx.conf "$DIR/nginx.conf"
docker pull -q nginx:1.29-alpine

ACME="$DIR/acme/acme.sh"
[ -x "$ACME" ] || install -m 700 /root/.acme.sh/acme.sh "$ACME"
if [ ! -s "$DIR/certs/fullchain.pem" ]; then
	trap 'docker start cb-edgenode >/dev/null' EXIT
	"$ACME" --home "$DIR/acme" --issue --standalone --server letsencrypt -d "$HOST" \
		--pre-hook "docker stop -t 10 cb-edgenode" --post-hook "docker start cb-edgenode"
	"$ACME" --home "$DIR/acme" --install-cert --ecc -d "$HOST" \
		--fullchain-file "$DIR/certs/fullchain.pem" --key-file "$DIR/certs/key.pem" \
		--reloadcmd "docker restart $NAME || true"
fi
echo "41 4 * * * root $ACME --cron --home $DIR/acme >/dev/null 2>&1" > /etc/cron.d/manhwa-proxy

docker rm -f "$NAME" >/dev/null 2>&1 || true
docker run -d --name "$NAME" --restart unless-stopped --read-only \
	--tmpfs /var/cache/nginx --tmpfs /run --tmpfs /tmp \
	--cap-drop ALL --cap-add SETUID --cap-add SETGID --cap-add CHOWN --cap-add DAC_OVERRIDE \
	--security-opt no-new-privileges --memory 96m \
	--log-opt max-size=10m --log-opt max-file=3 -p 8443:8443 \
	-v "$DIR/nginx.conf:/etc/nginx/conf.d/default.conf:ro" -v "$DIR/certs:/certs:ro" \
	nginx:1.29-alpine >/dev/null
sleep 3
docker exec "$NAME" nginx -t
docker ps --format '{{.Names}} {{.Status}}'
