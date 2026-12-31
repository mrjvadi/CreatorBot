# نصب monitord

هیچ‌کدام از این‌ها هنوز روی سرور اجرا نشده است. همه در `/opt/creatorbot`.

## پیش‌نیاز
1. NATS: `natsauth` با نسخهٔ تازهٔ `platform-nats` دوباره اجرا شود (نقش `monitor` و مجوز
   `observe` برای agentd) و `cb-nats` پیکربندی را بازخوانی کند (هرگز `docker kill -s HUP`).
2. agentd با کد تازه (عملیات `observe`) بالا بیاید.
3. برای «صاحب ربات» (`/check`، `/bot`) مجوزهای `../BRIEF-OUTSIDE.md` بند ۱ لازم است؛
   بدون آن بقیهٔ ربات کار می‌کند.

## دیتابیس
رمز را در `.env` با نام `MONITOR_DB_PASSWORD` بگذارید (فقط حرف و رقم).

رمزها روی خط فرمان نمی‌آیند (`printf` داخلی shell است و مقدارها از محیط خوانده می‌شوند).

```sh
set -a; . ./.env; set +a
docker exec -i cb-postgres psql -U postgres -c 'create database monitor'
export MONITOR_MIGRATE_DSN="postgres://postgres:$PG_PASSWORD@postgres:5432/monitor?sslmode=disable"
docker compose run --rm -e MONITOR_MIGRATE_DSN monitord migrate
{
  printf "\\set password '%s'\n" "$MONITOR_DB_PASSWORD"
  echo "create role monitor_svc login password :'password' in role monitor_app;"
  echo "revoke connect on database monitor from public;"
  echo "grant connect on database monitor to monitor_svc;"
} | docker exec -i cb-postgres psql -U postgres -v ON_ERROR_STOP=1 -d monitor
unset MONITOR_MIGRATE_DSN
docker compose up -d monitord
```

`backup.sh` دیتابیس `monitor` را وقتی وجود داشته باشد پشتیبان می‌گیرد.

## به‌روزرسانی
`release/platform.sh <نام> monitord` ایمیج می‌سازد ولی مهاجرت‌های monitord را اعمال نمی‌کند
(خودش ثبتشان می‌کند). پیش از بالا آوردن نسخهٔ تازه همان دستور `monitord migrate` بالا را
بزنید؛ بار اول، سرویس باید پیش از انتشار در compose اضافه شده باشد.

## نام متغیرها در `.env`
`MONITOR_DB_PASSWORD`، `MONITOR_BOT_TOKEN`، `MONITOR_OWNER_ID`، `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)`، `PUBLIC_URL`، `IMAGE_TAG`.

## ربات گروه
ربات را با BotFather بسازید (privacy mode روشن بماند)، به گروه اضافه کنید و شناسهٔ گروه و
افراد مجاز را ثبت کنید (از پنل، صفحهٔ «پایش ← تنظیمات»، هم می‌شود):

```sh
docker compose run --rm monitord recipients group <شناسهٔ گروه، منفی>
docker compose run --rm monitord recipients allow <شناسهٔ کاربر> <...>
docker compose run --rm monitord recipients          # نمایش
```

اگر چند ربات در گروه است، `/check@نام_ربات` بنویسید.

## HEALTH_TARGETS
فهرست `compose.monitor.yml` از روی کد و compose تولید نوشته شده؛ هر کدام `/healthz` دارد و
روی شبکهٔ `cb-products` است. `postgres` و `redis` HTTP ندارند و `cb-docker-socket-proxy` روی
شبکهٔ دیگری است (این‌ها از وضعیت کانتینر دیده می‌شوند). اگر `groupwatchd` (۸۰۹۲)،
`mediaarchived` (۸۰۹۳) یا `aigated` (۸۰۹۴) در stack بودند، اضافه‌شان کنید.
`platformbotsd` در فهرست است، پس پیش از monitord نصبش کنید.

## نگهبان (M5)
```sh
install -m 700 watchdog/watchdog.sh /opt/creatorbot/bin/watchdog.sh
install -m 644 watchdog/creatorbot-watchdog.cron /etc/cron.d/creatorbot-watchdog
install -m 600 /dev/null /opt/creatorbot/watchdog.env   # فقط بار اول؛ بعد متغیرها را بنویسید
```
نام‌ها: `WATCHDOG_BOT_TOKEN`، `WATCHDOG_CHAT_ID` (الزامی)؛ `WATCHDOG_OFF`، `WATCHDOG_LANG`،
`WATCHDOG_NAME`، `WATCHDOG_CONTAINERS`، `WATCHDOG_STRIKES`، `WATCHDOG_STATE_DIR`،
`WATCHDOG_DISK_PATH`، `WATCHDOG_DISK_MIN_PERCENT`، `WATCHDOG_DISK_MIN_MB`،
`WATCHDOG_BACKUP_DIR` (خالی = بی‌بررسی)، `WATCHDOG_BACKUP_MAX_HOURS`، `HEARTBEAT_URL`،
`TELEGRAM_API_BASE`. کلید نگهبان همین `WATCHDOG_OFF` است، نه کلیدهای پنل.
