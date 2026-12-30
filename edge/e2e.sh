#!/usr/bin/env bash
# End-to-end proof of the edge server, to run before each release:
#   ./edge/e2e.sh
# Builds the real programs, starts a throwaway Postgres and runs them in
# containers (all named zz-edge-*, removed afterwards). Needs docker, go, curl
# and nats-server on PATH; reaches no server.
set -euo pipefail
base=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
mkdir "$work/bin" "$work/run"
containers="zz-edge-pg zz-edge-node zz-edge-edged zz-edge-creatord zz-edge-nats zz-edge-dns zz-edge-tg zz-edge-vpnd"
cleanup() {
  status=$?
  # shellcheck disable=SC2086
  docker rm -f $containers >/dev/null 2>&1 || true
  docker network rm zz-edge-main zz-edge-wan >/dev/null 2>&1 || true
  if [ "$status" = 0 ]; then rm -rf "$work"; else echo "logs are in $work/run" >&2; fi
}
for c in $containers; do
  if docker inspect "$c" >/dev/null 2>&1; then echo "$c already exists; remove it first" >&2; exit 1; fi
done
trap cleanup EXIT

build() { (cd "$base/$1" && CGO_ENABLED=0 go build -o "$work/bin/$2" "./cmd/$2"); }
build creator creatord
build edge edged
build edge edgenode
build products/vpn vpnd
build devstack fakedns
build devstack faketg
cp "$(command -v nats-server)" "$work/bin/"

docker run -d --name zz-edge-pg -e POSTGRES_PASSWORD=zz -e POSTGRES_DB=creator_test -p 127.0.0.1::5432 postgres:17-alpine >/dev/null
until docker exec zz-edge-pg pg_isready -h 127.0.0.1 -U postgres -q; do sleep 1; done
for f in "$base"/creator/migrations/*.sql; do
  docker exec -i -e PGOPTIONS="-c client_min_messages=warning" zz-edge-pg psql -q -v ON_ERROR_STOP=1 -U postgres -d creator_test <"$f" >/dev/null
done
port=$(docker port zz-edge-pg 5432/tcp | head -1 | sed 's/.*://')

cd "$base/creator"
ZZ_BIN="$work/bin" ZZ_DIR="$work/run" CREATOR_TEST_DSN="postgres://postgres:zz@127.0.0.1:$port/creator_test?sslmode=disable" \
  timeout 600 go test -tags edgee2e -count=1 -run TestZZEdgeProof ./internal/api/
echo "edge e2e: ok"
