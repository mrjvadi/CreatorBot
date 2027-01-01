# monitor

`monitord` پایش پلتفرم است (مشخصات: `SPEC.md`). از agentdها وضعیت کانتینرها و
سطرهای خطای پاک‌سازی‌شده را می‌گیرد، سلامت سرویس‌های مرکزی را می‌پرسد، تاریخچه را
در دیتابیس خودش نگه می‌دارد، هر مشکل را در یک پیام تلگرام خبر می‌دهد (و همان را
ویرایش می‌کند) و به پنل اپراتور روی `svc.v1.monitor.*` جواب می‌دهد
(قرارداد: `platform-contracts/monitor/v1`).

## اجرا

```sh
monitord migrate   # با MONITOR_MIGRATE_DSN (مالک دیتابیس)
monitord           # با نقش monitor_app
monitord recipients group -100123…   # گروه هشدار (none = پاک)
monitord recipients allow 111 222    # آدم‌های مجاز ربات گروه
monitord recipients                  # نمایش هر دو فهرست
monitord forget X  # کنار گذاشتن سرویس مرکزی‌ای که برداشته‌اید (مثل /forget ربات)
```

نقش دیتابیس `monitor_app` را مهاجرت می‌سازد؛ کاربر ورود جداگانه عضو آن می‌شود.
برای NATS فایل `monitor.env` از `platform-nats` لازم است، و agentdها باید با پیکربندی
تازهٔ NATS بالا بیایند تا `svc.v1.agent.<سرور>.observe` مجاز باشد.

| متغیر | پیش‌فرض | |
|---|---|---|
| `MONITOR_DSN` | — | الزامی |
| `MONITOR_MIGRATE_DSN` | `MONITOR_DSN` | فقط برای `migrate` |
| `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)` | — | الزامی |
| `NATS_URL` | `nats://127.0.0.1:4222` | به‌همراه `NATS_NKEY_SEED` |
| `MONITOR_BOT_TOKEN` | خالی | خالی یعنی چیزی به تلگرام فرستاده نمی‌شود؛ ثبت و پنل کار می‌کنند |
| `MONITOR_OWNER_ID` | خالی | گیرندهٔ هشدارها تا وقتی در پنل گیرنده‌ای ثبت نشده |
| `MONITOR_LANG` | `fa` | `fa` یا `en` |
| `TELEGRAM_API_BASE` | خالی | |
| `MONITOR_PANEL_URL` | خالی | دکمهٔ «باز کردن پنل» زیر هشدارها |
| `HEALTH_ADDR` | `:8089` | `/healthz` خود monitord |
| `HEALTH_TARGETS` | خالی | `walletd=http://cb-walletd:8089/healthz,...`؛ نام همان نام کانتینر بدون `cb-` |
| `MONITOR_API_CALLERS` | `panel` | |
| `JUDGE_EVERY` / `OBSERVE_EVERY` / `PROBE_EVERY` | `5s` / `30s` / `20s` | |

کلیدها (`monitoring`، `logs`، `digest`، `bot`، `check`، `test`، `restart`، `alert.<نوع>`) در دیتابیس‌اند و از
`svc.v1.monitor.settings.set` عوض می‌شوند. ثبت تاریخچه و پاک‌سازی خطاها کلید ندارند.

پیام‌ها خوانا هستند (LAW-MONITOR-02): هر هشدار فارسی روشن می‌گوید چه شده، کجا
(سرویس یا ربات با نام فارسی)، چند بار و چه باید کرد؛ متن خام خطا فقط جزئیات فنی
کوتاه و پاک‌سازی‌شده است. پنل هر ورود موفق و هر خطای لاگین را روی
`svc.v1.monitor.login` گزارش می‌کند (فقط نقش پنل می‌فرستد، فقط monitord جواب
می‌دهد)؛ این گزارش کلید خاموش و ساکت‌کردن ندارد و خطاهای تکراری یک روش و حساب
در 5 دقیقه در یک پیام با شمارش جمع می‌شوند.
نگهبان کلید خودش را دارد (`WATCHDOG_OFF`).

## ربات گروه

فقط افراد مجاز در گفت‌وگوهای ثبت‌شده (مالک در چت خصوصی خودش هم)؛ بقیه سکوت.
دستورها: `/status`، `/errors`، `/check` (ریپلای، شناسه، یا @نامی که ربات دیده)، `/bot`،
`/forget`، `/help`. کارت هر ربات دکمهٔ «آزمایش» و «راه‌اندازی دوباره» دارد (دومی تأیید
می‌خواهد و هر ربات دقیقه‌ای یک بار)؛ کلیدهایشان `test` و `restart`. `/bot <نام>` فقط
@username دقیق را پیدا می‌کند. دکمه‌های هشدار: دیدم (فوری)، ساکت ۱/۸/۲۴ ساعت، «حل شد»،
جزئیات، کنار گذاشتن سرویس حذف‌شده؛ ساکت، حل شد و کنار گذاشتن تأیید می‌خواهند. هر دستور
و دکمه با نام زننده در جدول `actions` می‌ماند.

نصب: `deploy/README.md`. نگهبان میزبان: `watchdog/`.

## محدودیت‌های فعلی

- تعداد کاربر از `/healthz` خود ربات می‌آید (آپلودر، VPN، محافظ)؛ ممبر و تبلیغ «معلوم نیست».
- آزمایش و راه‌اندازی دوباره به creatord، agentd و مجوزهای تازهٔ NATS نیاز دارند.

## آزمون

`./devstack/check.sh monitor` — Postgres موقت (`MONITOR_TEST_OWNER_DSN`) و
`nats-server` واقعی. `TestMemoryWith100Bots` خود باینری را با صد ربات اجرا می‌کند و
سقف حافظهٔ ۶۴ مگابایت را نگه می‌دارد.
