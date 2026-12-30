#!/usr/bin/env bash
# The gate of rules/25-code-quality.md. One command:
#
#   devstack/check.sh products/kit products/guardian products/uploader
#
# For each Go module: gofmt, go vet, golangci-lint (strict only for the
# modules in STRICT_LINT below), and `go test -race` against a throwaway
# Postgres, Redis and nats-server that this script starts in docker and
# removes on exit. Every DSN variable the tests read is exported, because with
# a wrong name hundreds of tests skip silently: the script counts passes and
# skips and fails on a skip it was not told to expect.
# For each web folder: i18n check, tsc, and a build into a scratch directory
# (the embedded dist/ is never touched).
# Last, the duplication guard: code copied between two products may not grow
# (devstack/cmd/dupguard, ceiling in devstack/dupguard.ceiling.tsv). DUPGUARD=0
# skips it, for a release snapshot that does not hold every product.
# And the text and copy guard of the named modules (devstack/cmd/langguard,
# ceilings in devstack/langguard.ceiling.tsv): Persian in Go code and breaches of
# rules/22-bot-ux.md §11.9 may not grow. LANGGUARD=0 skips it.
# And the 64-bit guard (devstack/cmd/int4guard): no int64 of the code may reach a
# parameter that Postgres reads as 32 bits. INT4GUARD=0 skips it.
set -euo pipefail

# Modules held to the full lint config today. Others skip lint for now.
STRICT_LINT=(products/kit products/member products/promo products/vpn mediaarchive groupwatch aigate monitor platformbots nilagent)
# Skip reasons that are expected (live services no gate can provide).
ALLOWED_SKIP='LIVE|real Telegram|REAL_TG|AGENT_TEST_DOCKER'
# Throwaway server images; they are already pulled on the dev machines.
PG_IMAGE=postgres:17-alpine
REDIS_IMAGE=redis:7-alpine
NATS_BIN_DIR_REL=devstack/deploy-prod/.build/redesign/natsbin

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/.." && pwd)"
# The go toolchain itself comes first: the /snap/bin/go wrapper prints nothing
# (and exits 0) when snapd was updated under a running editor.
export PATH="/snap/go/current/bin:$PATH:/snap/bin:$HOME/go/bin"
# The go snap loses output redirected straight to a file (and cannot write to
# /tmp): go output always goes through a pipe, logs live under the user's cache.
LOGS="${XDG_CACHE_HOME:-$HOME/.cache}/checksh/$$"
mkdir -p "$LOGS"

[ "$#" -gt 0 ] || { echo "usage: devstack/check.sh <module dir>..." >&2; exit 2; }

declare -a SUMMARY=()
FAILED=0
PG_NAME="" REDIS_NAME=""

note() { SUMMARY+=("$(printf '%-28s %-10s %s' "$1" "$2" "$3")"); }
fail() { FAILED=1; note "$1" "$2" "FAIL $3"; }

cleanup() {
	# Only containers this run created, by exact name.
	local n
	for n in "$PG_NAME" "$REDIS_NAME"; do
		[ -n "$n" ] && docker rm -f "$n" >/dev/null 2>&1 || true
	done
	rm -rf "$LOGS"
}
trap cleanup EXIT

rand() { head -c 18 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 20; }

# start_container <name> <image> <container port>: prints the host port.
start_container() {
	docker run -d --rm --name "$1" -p "127.0.0.1::$3" "$2" >/dev/null
	docker port "$1" "$3/tcp" | head -n1 | sed 's/.*://'
}

wait_for() { # wait_for <what> <command...>
	local what="$1" i; shift
	for i in $(seq 1 60); do "$@" >/dev/null 2>&1 && return 0; sleep 0.5; done
	echo "check: $what did not come up" >&2; return 1
}

PG_PASS="" PG_PORT="" REDIS_PORT=""

start_services() {
	[ -z "$PG_NAME" ] || return 0
	PG_PASS="$(rand)"
	PG_NAME="checksh-pg-$$"
	docker run -d --rm --name "$PG_NAME" -p 127.0.0.1::5432 -e "POSTGRES_PASSWORD=$PG_PASS" \
		--tmpfs /var/lib/postgresql/data "$PG_IMAGE" -c fsync=off -c max_connections=300 >/dev/null
	PG_PORT="$(docker port "$PG_NAME" 5432/tcp | head -n1 | sed 's/.*://')"
	REDIS_NAME="checksh-redis-$$"
	REDIS_PORT="$(start_container "$REDIS_NAME" "$REDIS_IMAGE" 6379)"
	wait_for postgres docker exec "$PG_NAME" pg_isready -U postgres
	sleep 1 # pg_isready answers during the init-time restart
	wait_for postgres docker exec "$PG_NAME" pg_isready -U postgres
	wait_for redis docker exec "$REDIS_NAME" redis-cli ping
	local nats="$ROOT/$NATS_BIN_DIR_REL"
	[ -x "$nats/nats-server" ] || command -v nats-server >/dev/null || {
		echo "check: no nats-server ($nats/nats-server or on PATH)" >&2; return 1; }
	[ -x "$nats/nats-server" ] && export PATH="$nats:$PATH"
	return 0
}

psql_admin() { docker exec -i "$PG_NAME" psql -U postgres -v ON_ERROR_STOP=1 -q "$@"; }

# prepare_db <database> <migration dir>: a database with every migration applied.
prepare_db() {
	local db="$1" dir="$2" f
	psql_admin -c "create database $db" >/dev/null
	for f in "$dir"/0*.sql; do psql_admin -d "$db" <"$f" >/dev/null; done
}

dsn() { echo "postgres://postgres:$PG_PASS@127.0.0.1:$PG_PORT/${1:-postgres}?sslmode=disable"; }

# export_env <module>: every variable the module's tests read (see its README).
export_env() {
	local mod="$1" base
	base="$(dsn postgres)"
	export REDIS_TEST_URL="redis://127.0.0.1:$REDIS_PORT/0"
	export PANEL_AUTH_TEST_REDIS_URL="redis://127.0.0.1:$REDIS_PORT/1"
	export KIT_MIGRATE_TEST_DSN="$base"
	case "$mod" in
	products/kit)
		export GUARDIAN_TEST_OWNER_DSN="$base" ;;
	products/guardian)
		export GUARDIAN_TEST_OWNER_DSN="$base" ;;
	products/uploader)
		prepare_db uploader_test "$ROOT/products/uploader/migrations"
		psql_admin -c "create role uploader_test_app login password 'app' in role uploader_app" >/dev/null
		export UPLOADER_TEST_OWNER_DSN="$(dsn uploader_test)"
		export UPLOADER_TEST_DSN="postgres://uploader_test_app:app@127.0.0.1:$PG_PORT/uploader_test?sslmode=disable" ;;
	creator)
		prepare_db creator_test "$ROOT/creator/migrations"
		export CREATOR_TEST_DSN="$(dsn creator_test)"
		export CREATOR_REQUIRE_DB=1 ;;
	ads)
		prepare_db ads_test "$ROOT/ads/migrations"
		export ADS_TEST_DSN="$(dsn ads_test)"
		export ADS_E2E_PG_ADMIN_DSN="$base" ;;
	products/member) export MEMBER_TEST_OWNER_DSN="$base" ;;
	products/promo) export PROMO_TEST_OWNER_DSN="$base" ;;
	products/vpn) export VPN_TEST_OWNER_DSN="$base" ;;
	mediaarchive) export MEDIAARCHIVE_TEST_OWNER_DSN="$base" ;;
	aigate) export AIGATE_TEST_OWNER_DSN="$base" ;;
	monitor) export MONITOR_TEST_OWNER_DSN="$base" ;;
	platformbots) export PLATFORMBOTS_TEST_OWNER_DSN="$base" ;;
	nilagent) export NILAGENT_TEST_OWNER_DSN="$base" ;;
	memberbot) export MEMBERBOT_TEST_OWNER_DSN="$base" ;;
	wallet)
		prepare_db wallet_test "$ROOT/wallet/migrations"
		export WALLET_TEST_DSN="$(dsn wallet_test)" ;;
	esac
}

in_list() { local x="$1"; shift; local y; for y in "$@"; do [ "$x" = "$y" ] && return 0; done; return 1; }

go_gofmt() {
	local mod="$1" out
	out="$(cd "$ROOT/$mod" && find . -name '*.go' -not -path './.cheapag/*' -not -path '*/node_modules/*' -print0 | xargs -0 -r gofmt -l)"
	if [ -n "$out" ]; then fail "$mod" gofmt "$(echo "$out" | head -3 | tr '\n' ' ')"; else note "$mod" gofmt ok; fi
}

go_vet() {
	local mod="$1" log="$LOGS/vet.log"
	if (cd "$ROOT/$mod" && go vet ./... 2>&1 | cat >"$log"); then note "$mod" vet ok
	else fail "$mod" vet "(see below)"; tail -n 15 "$log" >&2; fi
}

go_lint() {
	local mod="$1" log="$LOGS/lint.log"
	if ! in_list "$mod" "${STRICT_LINT[@]}"; then note "$mod" lint "skipped (not in STRICT_LINT)"; return; fi
	if (cd "$ROOT/$mod" && golangci-lint run --allow-serial-runners -c "$ROOT/.golangci.yml" ./... >"$log" 2>&1); then note "$mod" lint ok
	else fail "$mod" lint "(see below)"; tail -n 30 "$log" >&2; fi
}

go_test() {
	local mod="$1" log="$LOGS/test.log" pass skip failn unexpected
	export_env "$mod"
	(cd "$ROOT/$mod" && go test -race -timeout 45m -count=1 -p 1 -v ./... 2>&1 | cat >"$log") || {
		fail "$mod" test "(see below)"; { grep -E -B6 -A2 '^\s*--- FAIL|^panic:|^# ' "$log" || tail -n 25 "$log"; } | head -50 >&2; }
	pass="$(grep -cE '^\s*--- PASS' "$log" || true)"
	skip="$(grep -cE '^\s*--- SKIP' "$log" || true)"
	failn="$(grep -cE '^\s*--- FAIL' "$log" || true)"
	unexpected="$(awk '/^[[:space:]]*--- SKIP/ { print prev " <- " $0 } !/^[[:space:]]*(---|===)/ { prev = $0 }' "$log" | grep -vE "$ALLOWED_SKIP" || true)"
	if [ -n "$unexpected" ]; then
		fail "$mod" skips "unexpected skips (a wrong env name skips silently):"
		echo "$unexpected" | head -10 >&2
	fi
	note "$mod" tests "pass=$pass skip=$skip fail=$failn"
}

# web_check <module> <folder>: a page of the module, "web" or "webapp".
web_check() {
	local mod="$1" page="$2" dir="$ROOT/$1/$2" out="$LOGS/web-out"
	[ -f "$dir/package.json" ] || return 0
	if [ ! -d "$dir/node_modules" ]; then (cd "$dir" && npm ci --no-audit --no-fund >"$LOGS/npm.log" 2>&1) || { fail "$mod/$page" install "npm ci"; return; }; fi
	local step cmd
	for step in "i18n:npm run --silent check:i18n" "tsc:npm run --silent typecheck" "build:npm run --silent build -- --outDir $out --emptyOutDir"; do
		cmd="${step#*:}"
		case "$step" in
		i18n:*) grep -q '"check:i18n"' "$dir/package.json" || { note "$mod/$page" i18n "skipped (no script)"; continue; } ;;
		tsc:*) grep -q '"typecheck"' "$dir/package.json" || cmd="npx tsc --noEmit" ;;
		esac
		if (cd "$dir" && bash -c "$cmd" >"$LOGS/web.log" 2>&1); then note "$mod/$page" "${step%%:*}" ok
		else fail "$mod/$page" "${step%%:*}" "(see below)"; tail -n 15 "$LOGS/web.log" >&2; fi
	done
}

dup_guard() {
	local log="$LOGS/dup.log"
	[ "${DUPGUARD:-1}" != 0 ] || return 0
	echo "== duplication" >&2
	if (cd "$HERE" && go run ./cmd/dupguard -root "$ROOT" 2>&1 | cat >"$log"); then note duplication guard ok
	else fail duplication guard "(see above)"; fi
	cat "$log" >&2
}

# int4_guard <module>...: SQL parameters Postgres reads as 32 bits while the code
# sends 64 (devstack/cmd/int4guard). A Telegram id then fails only in production.
int4_guard() {
	local log="$LOGS/int4.log" mod mods=()
	[ "${INT4GUARD:-1}" != 0 ] || return 0
	for mod in "$@"; do
		mod="${mod%/}"
		[ "$mod" != products/kit ] && [ ! -d "$ROOT/$mod/migrations" ] && [ ! -d "$ROOT/$mod/internal/store/migrations" ] || mods+=("$mod")
	done
	[ "${#mods[@]}" -gt 0 ] || return 0
	echo "== 64-bit parameters" >&2
	start_services
	if (cd "$HERE" && go run ./cmd/int4guard -root "$ROOT" -dsn "$(dsn postgres)" "${mods[@]}" 2>&1 | cat >"$log"); then note int4 guard ok
	else fail int4 guard "(see above)"; fi
	cat "$log" >&2
}

lang_guard() {
	local log="$LOGS/lang.log"
	[ "${LANGGUARD:-1}" != 0 ] || return 0
	echo "== text and copy" >&2
	if (cd "$HERE" && go run ./cmd/langguard -root "$ROOT" "${@%/}" 2>&1 | cat >"$log"); then note language guard ok
	else fail language guard "(see above)"; fi
	cat "$log" >&2
}

for mod in "$@"; do
	mod="${mod%/}"
	[ -d "$ROOT/$mod" ] || { fail "$mod" setup "no such directory"; continue; }
	echo "== $mod" >&2
	if [ -f "$ROOT/$mod/go.mod" ]; then
		go_gofmt "$mod"; go_vet "$mod"; go_lint "$mod"
		start_services
		go_test "$mod"
	fi
	web_check "$mod" web
	web_check "$mod" webapp
done
int4_guard "$@"
dup_guard
lang_guard "$@"

echo
echo "================ summary ================"
printf '%s\n' "${SUMMARY[@]}"
echo "========================================="
if [ "$FAILED" -ne 0 ]; then echo "check: FAILED"; exit 1; fi
echo "check: all green"
