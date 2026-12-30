#!/usr/bin/env bash
# The watchdog of the monitor: a small script cron runs every minute on the
# host. It needs no NATS, Postgres or monitord. It tells Telegram, once per
# incident, when a core container is down, the disk is nearly full or the
# nightly backup is missing, and once more when that is over. Of the platform
# it only reads; the only files it changes are its own notes.
#
#   watchdog.sh            settings come from $WATCHDOG_ENV (README.md)
#
# No `set -x` here, ever: it would print the bot token.
set -uo pipefail
umask 077

ENV_FILE="${WATCHDOG_ENV:-/opt/creatorbot/watchdog.env}"
# shellcheck disable=SC1090
[ -r "$ENV_FILE" ] && { set -a; . "$ENV_FILE"; set +a; }

[ "${WATCHDOG_OFF:-0}" = 1 ] && exit 0

STATE="${WATCHDOG_STATE_DIR:-/var/lib/creatorbot-watchdog}"
CONTAINERS="${WATCHDOG_CONTAINERS:-cb-nats cb-postgres cb-agentd cb-paneld cb-monitord}"
STRIKES="${WATCHDOG_STRIKES:-2}"
DISK_PATH="${WATCHDOG_DISK_PATH:-/}"
DISK_MIN_PERCENT="${WATCHDOG_DISK_MIN_PERCENT:-10}"
DISK_MIN_MB="${WATCHDOG_DISK_MIN_MB:-3072}"
BACKUP_DIR="${WATCHDOG_BACKUP_DIR-/opt/creatorbot/backups}"
BACKUP_MAX_HOURS="${WATCHDOG_BACKUP_MAX_HOURS:-26}"
API="${TELEGRAM_API_BASE:-https://api.telegram.org}"
NAME="${WATCHDOG_NAME:-$(hostname)}"

mkdir -p "$STATE" || exit 1
# One run at a time: a slow Telegram must not stack runs up.
exec 9>"$STATE/.lock"
flock -n 9 || exit 0

text() { # text <key> [detail]
	local d="${2:-}"
	if [ "${WATCHDOG_LANG:-fa}" = en ]; then
		case "$1" in
		container) echo "🔴 $NAME: $d is not running" ;;
		docker) echo "🔴 $NAME: Docker does not answer" ;;
		disk) echo "🔴 $NAME: the disk is nearly full ($d MB free)" ;;
		backup) echo "🟠 $NAME: no nightly backup in the last $d hours" ;;
		over) echo "✅ $NAME: over: $d" ;;
		esac
	else
		case "$1" in
		container) echo "🔴 $NAME: $d روشن نیست" ;;
		docker) echo "🔴 $NAME: داکر جواب نمی‌دهد" ;;
		disk) echo "🔴 $NAME: دیسک رو به پر شدن است ($d مگابایت آزاد)" ;;
		backup) echo "🟠 $NAME: در $d ساعت گذشته پشتیبان شبانه ساخته نشده" ;;
		over) echo "✅ $NAME: برطرف شد: $d" ;;
		esac
	fi
}

# send <message>: true only when Telegram took it. The token goes in on stdin,
# never on the command line, where every user of the host could read it.
send() {
	[ -n "${WATCHDOG_BOT_TOKEN:-}" ] && [ -n "${WATCHDOG_CHAT_ID:-}" ] || {
		echo "watchdog: no bot token or chat: $1" >&2
		return 1
	}
	printf 'url = "%s/bot%s/sendMessage"\n' "$API" "$WATCHDOG_BOT_TOKEN" |
		curl -fsS -m 15 -o /dev/null --config - \
			--data-urlencode "chat_id=$WATCHDOG_CHAT_ID" --data-urlencode "text=$1" 2>/dev/null
}

# bad <incident> <strikes> <message>: tells it once, after it was seen this many
# runs in a row. A message that did not go out is tried again next minute.
bad() {
	local key="$1" need="$2" n=0
	[ -e "$STATE/$key.told" ] && return 0
	[ -r "$STATE/$key.seen" ] && n="$(tr -dc 0-9 <"$STATE/$key.seen")"
	n=$((${n:-0} + 1))
	echo "$n" >"$STATE/$key.seen"
	[ "$n" -ge "$need" ] || return 0
	send "$3" && printf '%s\n' "$3" >"$STATE/$key.told"
}

# good <incident>: says it is over, if it was told.
good() {
	local key="$1"
	rm -f -- "${STATE:?}/${key:?}.seen"
	[ -e "$STATE/$key.told" ] || return 0
	send "$(text over "$(cat "$STATE/$key.told")")" && rm -f -- "${STATE:?}/${key:?}.told"
}

containers() {
	local c state
	# Without a daemon nothing can be said of one container.
	if ! timeout 20 docker version >/dev/null 2>&1; then
		bad docker "$STRIKES" "$(text docker)"
		return
	fi
	good docker
	for c in $CONTAINERS; do
		state="$(timeout 20 docker inspect -f '{{.State.Running}} {{.State.Restarting}}' "$c" 2>/dev/null)"
		if [ "$state" = "true false" ]; then
			good "container-$c"
		else
			bad "container-$c" "$STRIKES" "$(text container "$c")"
		fi
	done
}

disk() {
	local free used
	read -r free used < <(df -Pk "$DISK_PATH" | awk 'NR==2 {sub("%","",$5); print int($4/1024), $5}')
	[ -n "${free:-}" ] && [ -n "${used:-}" ] || return 0
	if [ "$free" -lt "$DISK_MIN_MB" ] || [ $((100 - used)) -lt "$DISK_MIN_PERCENT" ]; then
		bad disk 1 "$(text disk "$free")"
	else
		good disk
	fi
}

# backup: a finished nightly backup is a directory "<stamp>Z" (hourly ones are
# "hourly-…", unfinished ones end in ".partial").
backup() {
	[ -n "$BACKUP_DIR" ] || return 0
	local fresh
	fresh="$(find "$BACKUP_DIR" -maxdepth 1 -type d -name '2*Z' -mmin "-$((BACKUP_MAX_HOURS * 60))" 2>/dev/null | head -n 1)"
	if [ -n "$fresh" ]; then
		good backup
	else
		bad backup 1 "$(text backup "$BACKUP_MAX_HOURS")"
	fi
}

# heartbeat tells an outside watcher the host is alive: a plain request with
# nothing of ours in it.
heartbeat() {
	[ -n "${HEARTBEAT_URL:-}" ] || return 0
	printf 'url = "%s"\n' "$HEARTBEAT_URL" | curl -fsS -m 10 -o /dev/null --config - 2>/dev/null || true
}

containers
disk
backup
heartbeat
