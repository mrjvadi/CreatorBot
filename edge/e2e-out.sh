#!/usr/bin/env bash
# End-to-end proof of requests out (edge/SPEC-FLEET.md), to run before each
# release that touches it:
#   ./edge/e2e-out.sh
# The real creatord, agentd, edged, tgproxy, edgenode and VPN product run on
# this machine's Docker with the overlays of edge/deploy, beside a stub panel
# and a stub Telegram. Everything it makes is removed afterwards; it reaches no
# server. It uses the networks cb-products, cb-restricted and zz-edge-wan and
# refuses to start when one of them exists.
set -euo pipefail
base=$(cd "$(dirname "$0")/.." && pwd)
for n in cb-products cb-restricted zz-edge-wan; do
  if docker network inspect "$n" >/dev/null 2>&1; then echo "network $n already exists; not starting" >&2; exit 1; fi
done
work=$(mktemp -d -t zz-edge-out.XXXXXX)
tag=zz-e2e
mkdir -p "${work:?}"/{bin,run,data,env,tls,nats-auth/env,edged-data,edge}
project=zzedgee2e
images="creatord agentd edged tgproxy dockerfilter faketg e2estub vpn"
cleanup() {
  status=$?
  kill "$watcher" 2>/dev/null || true
  for c in $(docker ps -aq --filter label=zz.edge.e2e=1) $(docker ps -aq --filter "label=com.docker.compose.project=$project") \
    $(docker ps -aq --filter name=zz-edge-out-); do
    if [ "$status" != 0 ]; then docker logs "$c" >"${work:?}/run/$(docker inspect -f '{{.Name}}' "$c" | tr -d /).log" 2>&1 || true; fi
    docker rm -f "$c" >/dev/null 2>&1 || true
  done
  docker volume rm "${project}_zz-pgdata" >/dev/null 2>&1 || true
  for n in cb-products cb-restricted zz-edge-wan "${project}_docker-api"; do docker network rm "$n" >/dev/null 2>&1 || true; done
  for i in $images; do docker rmi "creatorbot/$i:$tag" >/dev/null 2>&1 || true; done
  if [ "$status" = 0 ]; then rm -rf "${work:?}"; else echo "logs are in ${work:?}/run" >&2; fi
}
# The agent removes a product container that fails: keep what each one said.
(set +e; while :; do
  for c in $(docker ps -aq --filter label=zz.edge.e2e=1); do docker logs "$c" >"${work:?}/run/product-$c.log" 2>&1; done
  sleep 1
done) >/dev/null 2>&1 &
watcher=$!
trap cleanup EXIT

build() { (cd "$base/$1" && CGO_ENABLED=0 go build -tags edgee2e -o "${work:?}/bin/$2" "$3"); }
build creator creatord ./cmd/creatord
build agentmanager agentd ./cmd/agentd
build edge edged ./cmd/edged
build edge edgenode ./cmd/edgenode
build edge tgproxy ./cmd/tgproxy
build edge dockerfilter ./e2e/dockerfilter
build devstack faketg ./cmd/faketg
build products/vpn e2estub ./internal/e2estub
build products/vpn vpn ./cmd/vpnd

# A throwaway authority for the stub Telegram; the product image trusts it.
(cd "$work/tls" && openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=zz-e2e-ca" -keyout ca.key -out ca.crt \
  && openssl req -newkey rsa:2048 -nodes -subj "/CN=tgstub" -keyout leaf.key -out leaf.csr \
  && openssl x509 -req -days 2 -in leaf.csr -CA ca.crt -CAkey ca.key -CAcreateserial -out leaf.crt \
    -extfile <(echo "subjectAltName=DNS:tgstub")) >/dev/null 2>&1
cp "$work/tls/ca.crt" "$work/bin/ca.crt"
chmod 644 "$work/tls/leaf.key"
for i in $images; do
  {
    echo "FROM gcr.io/distroless/static-debian12:nonroot"
    echo "COPY $i /app"
    [ "$i" != vpn ] || echo "COPY ca.crt /etc/ssl/certs/ca-certificates.crt"
    echo 'ENTRYPOINT ["/app"]'
  } >"$work/Dockerfile.$i"
  docker build -q -f "$work/Dockerfile.$i" -t "creatorbot/$i:$tag" "$work/bin" >/dev/null
done
id=$(docker inspect -f '{{.Id}}' "creatorbot/vpn:$tag")

token="123456:zzE2Etokenzzzzzzzzzzzzzzzzzzzzzzzzz"
box=$(printf 'ab%.0s' $(seq 32))
dsn="postgres://postgres:zz@postgres:5432/vpn_e2e?sslmode=disable"
printf 'VPN_POSTGRES_DSN=%s\nVPN_ENCRYPTION_KEY=%s\nTELEGRAM_API_BASE=https://tgstub:8443\nVPN_SUBPAGE=1\n' "$dsn" "$box" >"$work/env/vpn.env"
printf 'PRODUCT_MIGRATE_DSN=%s\n' "$dsn" >"$work/env/vpn.migrate.env"
: >"$work/nats-auth/env/edge.env"
cat >"$work/.env" <<ENV
IMAGE_TAG=$tag
ZZ_USER=$(id -u):$(id -g)
ZZ_WORK=$work
ZZ_EDGE_IP=192.0.2.12
ZZ_PANEL_IP=192.0.2.12
ZZ_BOT_TOKEN=$token
ZZ_PRODUCT_IMAGE=creatorbot-e2e/vpn@$id
SERVICE_HMAC_SECRET=secret
SETTINGS_KEY=$(head -c 32 /dev/zero | base64)
BOTS_DOMAIN=example.net
EDGE_IMAGE=example/edgenode@sha256:$(printf 'a%.0s' $(seq 64))
EDGE_ACME_EMAIL=ops@example.com
PANEL_DOMAIN=c.panel.example.org
TELEGRAM_API_BASE=https://tgstub:8443
OUTGOING_KEY=$(printf 'k%.0s' $(seq 40))
OUTGOING_MIN_VERSION=0.5.0
ZZ_PG_PORT=55439
DNS_RESOLVERS=127.0.0.1:9
ENV
cp "$base"/edge/e2e/compose.*.yml "$base"/edge/deploy/compose.edge.yml "$base"/edge/deploy/compose.restricted.yml "$work"/
# The outside network: addresses an edge accepts as public, used only here.
docker network create --subnet 192.0.2.12/24 zz-edge-wan >/dev/null

compose() { docker compose -p "$project" --project-directory "$work" --env-file "$work/.env" -f "$work/compose.base.yml" "$@"; }
compose up -d --wait postgres >/dev/null 2>&1
for f in "$base"/creator/migrations/*.sql; do
  compose exec -T -e PGOPTIONS="-c client_min_messages=warning" postgres psql -q -v ON_ERROR_STOP=1 -U postgres -d creator_test <"$f" >/dev/null
done
cd "$base/creator"
ZZ_BIN="$work/bin" ZZ_DIR="$work/run" ZZ_WORK="$work" ZZ_PROJECT="$project" ZZ_BOT_TOKEN="$token" ZZ_BOX="$box" ZZ_IMAGE_ID="$id" \
  CREATOR_TEST_DSN="postgres://postgres:zz@127.0.0.1:55439/creator_test?sslmode=disable" \
  timeout 1500 go test -tags edgee2e -count=1 -timeout 25m -run TestZZOutProof -v ./internal/api/
echo "edge e2e (requests out): ok"
