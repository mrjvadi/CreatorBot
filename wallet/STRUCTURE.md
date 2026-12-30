# ساختار — دو سرویس، نه یکی

## تصمیم

`walletd` و `walletbot` **دو باینری، دو container، دو deploy مستقل**اند.

```
┌─────────────┐        ┌──────────┐        ┌─────────────┐
│  walletbot  │──NATS─→│   NATS   │←─NATS──│ سایر سرویس‌ها│
│ (رابط کاربر)│        └────┬─────┘        └─────────────┘
└─────────────┘             │
                            ↓
                      ┌───────────┐      ┌──────────┐
                      │  walletd  │─────→│ Postgres │
                      │ (دفتر کل) │      └──────────┘
                      └───────────┘
```

**`walletd` تنها چیزی است که به دیتابیسِ ولت وصل می‌شود.**
`walletbot` هیچ `POSTGRES_DSN` ای ندارد و نمی‌تواند داشته باشد.

## چرا

در botpay این دو یک پراسس بودند: `internal/tgbot` مستقیم `store` را صدا می‌زد
و `payresponder` هم همان `store` را. یعنی رابطِ کاربر و دفترِ پول یک محدودهٔ
اعتماد داشتند. سه پیامد داشت:

1. **سطحِ حملهٔ ربات = سطحِ دسترسیِ دفتر.** یک باگ در هندلرِ یک دکمهٔ تلگرام،
   در همان پراسسی زندگی می‌کرد که `UPDATE wallets SET ton_balance` می‌زد.
2. **مقیاس‌پذیریِ قفل‌شده.** رباتِ تلگرام I/O-bound است و با تعداد کاربر
   بالا می‌رود؛ دفترِ پول باید محدود و سریالایز بماند. یک باینری یعنی
   نمی‌شود این دو را جدا scale کرد.
3. **deployِ مشترک.** تغییرِ متنِ یک دکمه، همان باینری‌ای را restart می‌کرد که
   مسیرِ پول را سرو می‌کند.

حالا رابطِ کاربر فقط یک مصرف‌کنندهٔ دیگرِ `pay.*` است — دقیقاً مثل
`botmanager` یا `ads-bot`. هیچ امتیازِ ویژه‌ای ندارد.

## قاعده

> `walletbot` هیچ چیزی نمی‌تواند بکند که یک سرویسِ دیگر نتواند.

عمل: هرچه ربات لازم دارد یک subjectِ walletd است، نه دسترسیِ DB. subjectهای ربات
(`statement`، `p2p`، `withdraw.request`، `withdrawals`، `withdraw.cancel`، به‌علاوهٔ `balance`)
عمداً **جدا از** `transfer`/`pay`/`hold`/`capture`/`release` هستند: رباتِ نفوذشده نباید
subjectِ عمومیِ انتقال را داشته باشد. subjectهای ادمین (`admin.*`) فقط نقشِ `panel`
(و `admin.withdraw.totals` برای `creator`). جزئیات و مدلِ تهدید: `WITHDRAW.md`.

جدولِ سرویس ← subject (منبع: `platform-nats/roles.go`):

| سرویس / نقش | subjectهای wallet که publish می‌کند |
|---|---|
| `walletbot` | `balance`، `statement`، `p2p`، `limits`، `withdraw.request`، `withdrawals`، `withdraw.cancel`، `notices.claim`، `notices.ack` (+ `creator.topup(s)`) |
| `creatorbot` | `balance` (+ subjectهای مشتریِ creator) |
| `adsbot` | `balance` (+ subjectهای مشتریِ ads) |
| `panel` | `balance`، `statement`، `withdrawals`، `admin.withdrawals`، `admin.withdraw.claim`، `admin.withdraw.decide`، `admin.withdraw.totals` |
| `creator` | `hold`، `capture`، `release`، `transfer`، `balance`، `admin.withdraw.totals` |
| `ads` | `transfer`، `balance` |

اگر ربات به قابلیتی نیاز داشت، آن قابلیت یک subject روی `walletd` می‌شود —
نه یک کوئریِ مستقیم. این قاعده استثنا ندارد. اولین باری که «فقط برای این یک
مورد» به ربات دسترسیِ DB بدهیم، همهٔ دلایلِ بالا برمی‌گردند.

## چطور walletd به کاربر خبر می‌دهد بی‌آنکه توکنِ تلگرام داشته باشد

با **outbox تراکنشی**: تصمیمِ اپراتور (تأیید/ردّ برداشت) و ردیفِ یادآور در یک تراکنشِ Postgres نوشته می‌شوند
(`user_notices`، migration `0006`). `walletbot` آن‌ها را با `notices.claim` می‌گیرد (lease دو دقیقه‌ای،
`for update skip locked`)، به تلگرام می‌فرستد و `notices.ack` می‌دهد. walletd هیچ‌وقت به تلگرام وصل نمی‌شود و ربات
هیچ‌وقت به دیتابیس. تحویل **حداقل یک‌بار** است: crash بین ارسال و ack یک پیامِ تکراری می‌دهد، نه پیامِ گم‌شده
(`WITHDRAW.md` §۶٫۱).

## چیدمان

```
wallet/
├── cmd/
│   ├── walletd/              # سرویسِ دفتر — تنها مالکِ دیتابیس
│   └── walletbot/            # رابطِ تلگرام — فقط NATS
│
├── internal/
│   ├── money/                ✅ Asset، Amount، Positive، Registry
│   ├── ledger/               ✅ دفترِ دوطرفه، Holds
│   ├── policy/               ✅ سیاستِ پرداخت (اول اعتبار، بعد TON)
│   │
│   ├── store/                ⬜ pgx — تنها walletd import می‌کند
│   ├── payapi/               ⬜ هندلرهای pay.* — تنها walletd
│   ├── ton/                  ⬜ watcher زنجیره — تنها walletd
│   │
│   ├── payclient/            ⬜ کلاینتِ pay.* — هر مصرف‌کننده‌ای
│   └── botui/                ✅ هندلرها، متن‌ها و کیبوردها — تنها walletbot (روی `platform-sdk-go/tg` و `botkit`)
│
├── migrations/               ✅ schema + تستِ ثابت‌ها
└── deploy/                   ⬜ دو Dockerfile، دو سرویس در compose
```

مرزِ import که باید در review چک شود:

| پکیج | چه کسی می‌تواند import کند |
|---|---|
| `internal/store` | فقط `cmd/walletd` و `internal/payapi` |
| `internal/botui` | فقط `cmd/walletbot` |
| `internal/payclient` | هر کسی |
| `internal/tonaddr` | هر کسی (فقط اعتبارسنجی آدرس، بدونِ شبکه) |
| `internal/money`, `ledger`, `policy` | هر کسی |

---

## بدونِ GORM

`internal/store` با **pgx/v5** نوشته می‌شود، مستقیم با SQL.

دلایل — بیرون از سلیقه:

- **در botpay دو جا قفلِ ردیف هیچ کاری نمی‌کرد** چون
  `db.Set("gorm:query_option", "FOR UPDATE")` یک API از GORM v1 است و ریپو
  روی v2 بود. کد درست به نظر می‌رسید، کامنتش ادعای قفل می‌کرد، و قفلی وجود
  نداشت. SQL خام این حالت را ندارد: `FOR UPDATE` یا در کوئری هست یا نیست.
- `AutoMigrate` schema را از struct می‌سازد. ثابت‌های این سیستم — تراز شدنِ
  تراکنش، منفی نشدنِ موجودی، یکتا بودنِ کلیدِ idempotency — **trigger و
  constraint**اند، نه tag. AutoMigrate آن‌ها را نمی‌سازد و بدتر، می‌تواند
  حذفشان کند.
- کوئریِ تولیدشده در مسیرِ پول یعنی planی که نمی‌بینی. اینجا هر کوئری
  خوانده و `EXPLAIN` می‌شود.

**قانون:** هیچ ORM ای در این ریپو. `migrations/*.sql` منبعِ حقیقتِ schema است
و با فایل اجرا می‌شود، نه از روی struct تولید.

## بدونِ کتابخانهٔ ربات تلگرام

(به‌روزشده ۲۰۲۶-۱۱-۰۶: به‌جای `internal/tg` از `platform-sdk-go/tg` و `platform-sdk-go/botkit` استفاده می‌شود؛ هر دو روی `net/http` و بدونِ کتابخانهٔ شخص ثالث‌اند. متنِ زیر دلیلِ اصلی را نگه می‌دارد.)

`tg` یک کلاینتِ کوچکِ Bot API روی `net/http` است.

چیزی که واقعاً لازم است: `getUpdates` (long polling) یا webhook،
`sendMessage`، `editMessageText`، `answerCallbackQuery`، `deleteMessage`.
این‌ها چند endpointِ JSON اند.

دلیل: این ربات رو به پولِ مردم است. وابستگیِ شخصِ ثالثی که پارس کردنِ
updateها و مدلِ همزمانی‌اش را کنترل نمی‌کنیم، در این مسیر بدهیِ ناخواسته است.
botpay از `gotd`/کتابخانهٔ bot استفاده می‌کرد و همان وابستگی‌ها در go.sum
سرویسِ مالی می‌نشستند.

دامنهٔ کلاینت عمداً کوچک می‌ماند: هرچه لازم نیست، نوشته نمی‌شود.

---

## وضعیتِ فعلی

| قطعه | وضعیت |
|---|---|
| `money` — با `Positive`، اعشارِ ۹، پارسِ بدونِ float | ✅ تست‌شده |
| `ledger` — دوطرفه، holds، قانونِ عدمِ برداشتِ CREDIT | ✅ تست‌شده |
| `policy` — اول اعتبار بعد TON، یک تراکنشِ اتمیک | ✅ تست‌شده |
| `migrations` — schema + ۱۰ ثابت در سطحِ DB | ✅ روی Postgres ۱۶ اجرا و تست شد |
| `migrations/0004` سقفِ روزانهٔ P2P، `0005` برداشت‌ها (+ trigger: ورودِ ارزش به حسابِ external فقط با برداشتِ تأییدشده) | ✅ تست‌شده، `invariants_test.sql` گسترش یافت |
| `store` — `P2PTransfer`، `Statement`، برداشت‌ها (`CreateWithdrawal`، `Approve/Reject/CancelWithdrawal`) | ✅ تست‌شده روی Postgres (هم‌زمانی، race) |
| `walletapi` — `p2p`، `statement`، `withdraw.*`، `admin.withdraw.*` | ✅ تست‌شده (`WITHDRAW.md`) |
| `tonaddr` — اعتبارسنجی آدرسِ TON بدونِ شبکه | ✅ تست‌شده |
| `store` (pgx) | ⬜ بعدی |
| `payapi` (هندلرهای `pay.*`) | ⬜ |
| `payclient` | ⬜ |
| `ton` watcher | ⬜ |
| `botui` + `cmd/walletbot` (روی `botkit`؛ `internal/tg` ساخته نشد، رجوع README) | ✅ تست‌شده با Bot API جعلی |
| دو Dockerfile + compose | ⬜ |

## قدمِ بعدی

ترتیبِ پیشنهادی:

۱. `store` با pgx — `OpenAccount`، `Post`، `Balance`، `ByIdempotencyKey`،
   هر کدام در یک تراکنشِ دیتابیس با `SELECT ... FOR UPDATE` روی حساب‌های درگیر.
   `ByIdempotencyKey` باید **داخلِ همان تراکنشِ قفل‌شده** باشد — همان درسی که
   `Pay` این هفته داد و `Deduct` در botpay نداشت.
۲. `payapi` — سازگاریِ رو به عقب با subjectهای `pay.*` موجود تا
   `botmanager` / `ads-bot` / `revenue-service` نشکنند، و یک `v2` جدا با
   مبلغِ `int64` nano به‌جای `float64`.
۳. `payclient` + `tg` + `botui`.
