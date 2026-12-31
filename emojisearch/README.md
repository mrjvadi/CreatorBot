# emojisearch

جست‌وجوی ایموجی سفارشی تلگرام برای محصول‌ها. فقط حساب کاربری می‌تواند جست‌وجو کند، پس
این سرویس از `tgagent` می‌پرسد و به محصول فقط نام مجموعه و شناسهٔ ایموجی می‌دهد.

- موضوع: `svc.v1.emoji.search` (قرارداد `platform-contracts/emoji/v1`)، صف `emojisearch`.
- کش یک‌روزه در حافظه.
- فراخوانندهٔ `tgagent`: `emoji-search`. تا مالک آن را در `callers` یک حساب ننویسد جواب
  «خاموش» است و زبانهٔ جست‌وجو یک خط می‌گوید هنوز فعال نشده؛ ذخیره‌شده‌ها و افزودن با لینک
  کار می‌کنند. «خاموش» تا ۳۰ ثانیه به خاطر سپرده می‌شود و از سقف‌ها کم نمی‌کند.
- پس از برداشتن اجازه، جواب‌های کش‌شده تا یک روز داده می‌شوند.

متغیرها: `NATS_URL`، اعتبارنامهٔ NATS نقش `emojisearch`، `TGAGENT_CALLER_KEY` (یا `_FILE`)،
`HEALTH_ADDR` (پیش‌فرض `:8094`). سلامت: `/healthz`، `/readyz`، و `emojisearchd -healthcheck`.

## سقف‌ها و شناسهٔ ربات

هر ربات ۳۰ و همه با هم ۱۲۰ جست‌وجوی تازه در ۱۰ دقیقه (`DefaultLimits`)؛ جواب از کش حساب
نمی‌شود. پنل هم هر مدیر را به ۳۰ در دقیقه محدود می‌کند.

شناسهٔ ربات در درخواست فقط **ادعا** است (نقش `product` روی NATS مشترک است). رباتی که دروغ
بگوید حداکثر می‌تواند:

- سهم ۳۰تایی یک ربات دیگر را تمام کند، یا
- با شناسه‌های ساختگی کل ۱۲۰تا را بگیرد تا بقیه تا پایان همان پنجره «زیاد جست‌وجو شد» بگیرند.

چیزی دربارهٔ حساب یا ایموجی‌های ربات دیگر به دست نمی‌آورد (فقط نام مجموعه‌های عمومی و
شناسه‌ها برمی‌گردد) و بار حساب تلگرام از سقف کل بیشتر نمی‌شود.

## نصب

نصب شد: rel46p، ۲۰۲۶-۱۲-۲۸ (اجازهٔ مالک در پنل، قدم ۵، مانده). هیچ قدمی بدون اجازهٔ مالک اجرا نشود. `<name>` نام انتشار است.

پیش‌نیاز: آماده و فرستادن انتشار (به سرویس‌ها دست نمی‌زند). ترتیب سرویس‌ها مهم است:

```sh
devstack/release/platform.sh <name> tgagentd emojisearchd
devstack/release/platform-publish.sh <name> ship
devstack/release/platform-publish.sh <name> rehearse
```

`rehearse` باید قاعده‌ای را که فقط روی سرور است نشان ندهد.

### ۱) نقش‌های NATS (روی سرور، در `/opt/creatorbot`)

```sh
cp -a nats-auth "backups/nats-auth-before-emojisearch"
releases/<name>/natsauth gen -dir nats-auth -servers "$(grep '^SERVER_ID=' .env | cut -d= -f2-)" >/dev/null
cp -f nats-auth/nats.conf nats-auth/auth.conf nats-auth/server/; chmod 644 nats-auth/server/*
docker exec cb-nats nats-server -t -c /etc/nats/nats.conf
kill -HUP "$(docker inspect -f '{{.State.Pid}}' cb-nats)"   # هرگز docker kill -s HUP
docker logs --since 20s cb-nats 2>&1 | grep -i reload
test -s nats-auth/env/emojisearch.env && echo ok
```

اگر `nats-server -t` خطا داد، پیش از HUP فایل‌های پشتیبان را برگردانید.

### ۲) کلید

فقط کلید مشتق‌شدهٔ همین فراخواننده در `.env` می‌رود، نه راز اصلی؛ چیزی چاپ نمی‌شود:

```sh
python3 - <<'PY'
import hmac, hashlib
env = dict(l.strip().split('=', 1) for l in open('.env') if '=' in l and not l.startswith('#'))
m = env.get('SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)', '').strip().strip('"').strip("'")
if not m:
    raise SystemExit('SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed) missing in .env')
if 'EMOJISEARCH_CALLER_KEY' not in env:
    with open('.env', 'a') as f:
        f.write('\nEMOJISEARCH_CALLER_KEY=%s\n' % hmac.new(m.encode(), b'emoji-search', hashlib.sha256).hexdigest())
PY
```

با چرخاندن `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)` این خط را پاک کنید و دوباره بسازید.

### ۳) نسخهٔ tgagent

باید `tgagentd` ساخته‌شده از درختی باشد که فراخوانندهٔ `emoji-search` و ابزارهای ایموجی را
دارد (`tgagent/internal/daemon/emoji.go`). نسخهٔ پیش از آن همیشه «خاموش» جواب می‌دهد.
انتشار قدم ۴ آن را هم به‌روز می‌کند. نشست حساب‌ها روی volume می‌ماند.

### ۴) سرویس

`emojisearch/deploy/compose.emojisearch.yml` کنار compose سرور کپی شود و به **آخر**
`COMPOSE_FILE` در `.env` اضافه شود. تا `nats-auth/env/emojisearch.env` و
`EMOJISEARCH_CALLER_KEY` نباشند این فایل همهٔ دستورهای compose را متوقف می‌کند.

```sh
docker compose config -q
```

سپس بلافاصله، از ماشین خودمان (تا پیش از آن image سرویس روی سرور فقط با نام انتشار هست):

```sh
devstack/release/platform-publish.sh <name> --confirm publish-<name>
```

بررسی: `docker inspect -f '{{.State.Health.Status}}' cb-emojisearchd` باید `healthy` شود.
برای هشدار مانیتورینگ، `emojisearchd=http://cb-emojisearchd:8094/healthz` به
`HEALTH_TARGETS` (`monitor/deploy/compose.monitor.yml`) اضافه شود.

زبانهٔ جست‌وجو در پنل محصول‌هایی دیده می‌شود که کتابخانهٔ ایموجی را دارند (promo،
guardian، member) و نسخهٔ تازه‌شان منتشر شده باشد.

### ۵) اجازهٔ مالک در پنل

در پنل اصلی: «حساب‌های تلگرام» ← یک حساب واردشده ← «سرویس‌های مجاز به استفاده» ←
`emoji-search` را تایپ و اضافه کنید ← «ذخیرهٔ سیاست». جست‌وجو از **همین** حساب انجام
می‌شود (اگر چند حساب باشد، اولین حساب واردشده). حداکثر ۳۰ ثانیه بعد کار می‌کند.

## برگشت

1. پنل: `emoji-search` را از حساب (و از تگ، اگر آنجا هست) بردارید.
2. سرور، پیش از دست زدن به `COMPOSE_FILE`: `docker compose rm -sf emojisearchd`.
3. `compose.emojisearch.yml` و `compose.<name>-emojisearchd.yml` را از `COMPOSE_FILE` و بعد
   خط `EMOJISEARCH_CALLER_KEY` را از `.env` بردارید؛ `docker compose config -q`.
4. در صورت نیاز tgagent قبلی: `compose.<name>-tgagentd.yml` را از `COMPOSE_FILE` بردارید و
   `docker compose up -d --no-deps tgagentd`.
5. قاعدهٔ NATS تازه بدون سرویس بی‌اثر است و می‌تواند بماند. برای برگرداندنش
   `backups/nats-auth-before-emojisearch` را برگردانید و دوباره `kill -HUP` بدهید (نه اگر
   بعدش انتشار دیگری قاعده عوض کرده).

بدون سرویس، پنل محصول دوباره «هنوز فعال نشده» نشان می‌دهد و بقیهٔ کتابخانه کار می‌کند.

## Caller key environment

| Name | Meaning |
|---|---|
| `TGAGENT_CALLER_KEY_FILE` | optional path to a file holding the tgagent caller key; used only when `TGAGENT_CALLER_KEY` is empty |
