#!/bin/bash
# CreatorBot V3 — Local Test Runner
# اجرا: chmod +x run.sh && ./run.sh
# توقف:  ./run.sh stop

set -e
ROOT="$(cd "$(dirname "$0")" && pwd)"
LOG_DIR="$ROOT/.logs"
PID_FILE="$ROOT/.run.pids"

mkdir -p "$LOG_DIR"

# ─── stop ────────────────────────────────────────────────────
if [ "$1" = "stop" ]; then
  if [ ! -f "$PID_FILE" ]; then echo "هیچ سرویسی در حال اجرا نیست."; exit 0; fi
  echo "⏹  در حال توقف سرویس‌ها..."
  while IFS= read -r line; do
    name="${line%%:*}"; pid="${line##*:}"
    kill "$pid" 2>/dev/null && echo "  ✓ $name ($pid)" || echo "  – $name ($pid) قبلاً متوقف شده"
  done < "$PID_FILE"
  rm -f "$PID_FILE"
  echo "✅ همه سرویس‌ها متوقف شدند."
  exit 0
fi

# ─── start check ─────────────────────────────────────────────
if [ -f "$PID_FILE" ]; then
  echo "⚠️  سرویس‌ها قبلاً در حال اجرا هستند. ابتدا: ./run.sh stop"
  exit 1
fi

# ─── helpers ─────────────────────────────────────────────────
start_service() {
  local name="$1"
  local dir="$2"
  local main_pkg="$3"
  echo -n "  ▶ $name ... "
  (
    cd "$dir"
    go run "$main_pkg" >> "$LOG_DIR/$name.log" 2>&1
  ) &
  local pid=$!
  echo "$name:$pid" >> "$PID_FILE"
  echo "PID $pid  (لاگ: .logs/$name.log)"
}

# ─── start ───────────────────────────────────────────────────
echo ""
echo "╔══════════════════════════════════════╗"
echo "║   CreatorBot V3  —  Local Testing   ║"
echo "╚══════════════════════════════════════╝"
echo ""
echo "📦 در حال راه‌اندازی سرویس‌ها..."
echo ""

# ۱. log-collector — قبل از همه، تا لاگ‌های startup بقیه‌ی سرویس‌ها هم
#    (که با log.AttachNATS به آن وصل می‌شوند) از همون اول جمع بشه
start_service "log-collector" "$ROOT/log-collector" "./cmd/..."
sleep 1

# ۲. BotPay یک سرویس مستقل است و باید جداگانه اجرا شود:
#    https://github.com/mrjvadi/botpay

# ۳. AgentManager و Image Registry مستقل‌اند:
#    https://github.com/mrjvadi/agentmanager
#    https://github.com/mrjvadi/imageRegistry
# License System مستقل است:
#    https://github.com/mrjvadi/licenseSystem

# ۴. Community/Fraud و Revenue در repositoryهای مستقل اجرا می‌شوند:
#    https://github.com/mrjvadi/communitySystem
#    https://github.com/mrjvadi/botpay

# ۵. webhook-gateway — دروازه‌ی webhook تلگرام (لازم اگر هر رباتی BOT_MODE=webhook باشد)
start_service "webhook-gateway" "$ROOT/webhook-gateway" "./cmd/..."
sleep 1

# ۶. Check Member Bot مستقل است:
#    https://github.com/mrjvadi/checkMemberBot

# ۷. AdsBot مستقل است و باید جداگانه اجرا شود:
#    https://github.com/mrjvadi/adsbot

# ۸. AgentManager از repository مستقل اجرا می‌شود.

# ۹. apimanager — دروازه‌ی HTTP (قبل از botmanager؛ به NATS/DB مشترک وصل است)
start_service "apimanager"  "$ROOT/platform/management/apimanager"  "./cmd/..."
sleep 1

# ۱۰. botmanager — آخرین (به همه وابسته است)
start_service "botmanager"  "$ROOT/platform/management/botmanager"  "./cmd/..."

echo ""
echo "✅ همه سرویس‌ها در پس‌زمینه شروع شدند."
echo ""
echo "📋 لاگ‌ها:"
echo "   tail -f .logs/<نام>.log"
echo "   tail -f .logs/*.log  (همه با هم)"
echo ""
echo "⏹  توقف:  ./run.sh stop"
echo ""

# ─── انتظار برای Ctrl+C ──────────────────────────────────────
trap '
  echo ""
  echo "⏹  دریافت سیگنال — در حال توقف..."
  bash "$ROOT/run.sh" stop
  exit 0
' INT TERM

# نگه داشتن اسکریپت تا Ctrl+C
wait
