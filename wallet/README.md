# wallet

`walletd`: دفترِ کل. ساختار: `STRUCTURE.md`، برنامه: `PLAN.md`.

## ساخت image

از ریشهٔ مخزن (نه از پوشهٔ سرویس؛ ماژول به `platform-contracts` و `platform-sdk-go` کنارش وابسته است):

```sh
docker build -f wallet/Dockerfile --build-arg VERSION=<version> -t registry/walletd:<version> .
```

متغیرهای محیطی در سرِ `wallet/Dockerfile` فهرست شده‌اند. migrationها داخل image نیستند؛ اپراتور با `psql` اجرا می‌کند.

احرازِ هویتِ NATS (`platform-nats`):

| متغیر | چیست |
|---|---|
| `NATS_NKEY_SEED` | seedِ NKeyِ نقشِ این سرویس (`SU…`)؛ **secret**، هرگز لاگ یا commit نشود. seedِ بدشکل = سرویس بالا نمی‌آید |
| `NATS_NKEY_SEED_FILE` | به‌جای seed: مسیرِ فایلی که seed در آن است (فقط یکی از این دو) |
| `NATS_INBOX_PREFIX` | پیشوندِ پاسخ‌های این نقش، مثلاً `_INBOX.<نقش>`؛ `platform-nats/cmd/natsauth` همراهِ seed می‌نویسد |

## حساب‌های سیستمی و منفی‌شدن (G-32)

فقط حسابی که نمایندهٔ پولِ **واردشده از بیرون** است اجازهٔ منفی‌شدن دارد
(`AllowNegative`، فهرست: `systemAccounts()` در `cmd/walletd/main.go`؛ تستِ
`accounts_test.go` همین فهرست را سنجاق می‌کند):

| حساب | منفی؟ | چرا |
|---|---|---|
| `chain:ton` | بله | خودِ بلاکچین؛ منفی = «این‌قدر TON واریز شده». منبعِ شارژِ خودکارِ TON (party: `external:ton`، رجوع `TONWATCH.md` §13)؛ creator موجودیِ آن را با آدرسِ واقعیِ واریز مقایسه می‌کند |
| `system:issuance:CREDIT` | بله | جایی که credit داخلی ساخته می‌شود |
| `system:treasury:TON` / `:CREDIT` | بله، **فعلاً** | شارژِ کارت/دستی (پولی که روی زنجیره نیست؛ بدونِ پشتوانه). شارژِ TONِ خودکار و شارژِ دستیِ method=`ton` دیگر از اینجا نمی‌آید، از `chain:ton` می‌آید. هیچ‌چیزِ داخلِ wallet سقفش نیست؛ `wallet.transfer` فقط «سرویسِ شناخته‌شده بودنِ» فراخوان را می‌سنجد، پس هر سرویسِ دارای کلید می‌تواند از آن بردارد (creator شارژ را می‌زند). تا وقتی card/manual از آن استفاده می‌کنند غیرمنفی نمی‌شود (اگر آن‌ها هم حسابِ پشتوانهٔ خودشان را گرفتند، مثل `system:ads` می‌شود) |
| `system:ads:*` | **نه** | escrowِ آگهی‌دهنده‌ها (بودجهٔ کمپین‌ها) |
| `system:revenue:*` | نه | درآمدِ پلتفرم |

پیش‌تر `system:ads:CREDIT` هم منفی‌پذیر باز می‌شد تا پرداخت پیش از هر واریزی
امتحان شود؛ نتیجه‌اش این بود که پایه‌ی «پولِ آگهی‌دهنده» برداشته می‌شد. حالا
واریزِ بودجه (`user → system:ads`) تنها ورودی، و پرداختِ اجاره‌کننده، کارمزد و
برگشتِ بودجه تنها خروجی‌هاست؛ دیتابیس تراکنشی را که موجودی را زیرِ صفر ببرد رد
می‌کند (`balance_never_negative_unless_allowed`)، و `ads` همین سقف را پیش از
رزروِ پاداش می‌سنجد (رجوع `ads/README.md`).

**مهاجرت:** `migrations/0003_ads_account_non_negative.sql` حساب‌های `system:ads:*` را
غیرمنفی می‌کند و idempotent است. اگر موجودیِ یکی از آن‌ها همین حالا منفی باشد
(دیتابیسِ dev که با پولِ تستی پرداخت کرده)، مهاجرت خطا **نمی‌دهد** و دفتر را
دست نمی‌زند: آن حساب را همان‌طور باقی می‌گذارد، `WARNING` با مقدارِ کسری می‌نویسد
(و walletd هم در startup همین را لاگ می‌کند). کسری را با یک transfer از خزانه به
`system:ads` جبران کنید (یا در dev دفتر را از نو بسازید) و فایل را دوباره اجرا کنید.

## دنیای بیرون (`external:*`)

`external:ton` طرفِ حسابِ `chain:ton` است (id همان نامِ دارایی با حروفِ کوچک؛ برای
دارایی‌های دیگر حسابی باز نمی‌شود و موجودی صفر می‌خواند). فقط **مبدأ** می‌تواند باشد:
`wallet.transfer` از `external:ton` یعنی «این TON از زنجیره رسید». مقصد/payer/payee/hold بودنِ
`external:*` با `invalid_argument` (reason `external_party_not_allowed`) رد می‌شود، چون
انتقال به آن پول را بدونِ هیچ حرکتی روی زنجیره از دفتر خارج می‌کرد. تنها استثنا مسیرِ برداشت
است (`WITHDRAW.md`): بعد از آنکه اپراتور TON را واقعاً فرستاد و تأیید کرد، payout به `chain:ton`
ثبت می‌شود، و خودِ دیتابیس (migration `0005`) هر ورودِ دیگر به حسابِ external را رد می‌کند.
`svc.v1.wallet.balance` برای `external:ton` موجودیِ `chain:ton` را برمی‌گرداند
(`-balance` = مجموعِ واریزهای اعتبارداده‌شده).

## چه کسی از چه حسابی برداشت می‌کند (`DEBIT_POLICY`)

HMAC فقط ثابت می‌کند فراخوان یک سرویسِ پلتفرم است، نه اینکه پولِ چه کسی را می‌تواند
جابه‌جا کند. پس `svc.v1.wallet.transfer` / `pay` / `hold` بعد از احراز هویت و **پیش از
هر خواندن و نوشتنی** چک می‌کنند سرویسِ فراخوان برای حسابِ مبدأ (`From` / `Payer` / `Party`)
قاعده دارد. نداشتن = `permission_denied` با reason `debit_not_allowed`؛ چیزی در دفتر
نمی‌ماند. (capture/release فقط روی holdهای همان سرویس کار می‌کنند، چون شناسهٔ hold
با نامِ سرویس scope می‌شود.)

پیش‌فرضِ داخلی (از grepِ تمامِ call siteها: creator برای hold/capture/release/شارژ، ads برای
بودجه/پرداخت/کارمزد/برگشت):

| سرویس | می‌تواند از این حساب‌ها بردارد |
|---|---|
| `creator` | `user:*`، `system:treasury`، `external:ton` (= حسابِ `chain:ton`) |
| `ads` | `user:*`، `system:ads` |
| هر سرویسِ دیگر، `bot_<id>` | هیچ‌کدام |

بنابراین خزانه را فقط creator می‌تواند خرج کند. با env بازنویسی می‌شود (جایگزینِ
کاملِ پیش‌فرض، نه افزودنی؛ خالی = پیش‌فرض):

```sh
DEBIT_POLICY='creator=user:*,system:treasury,external:ton;ads=user:*,system:ads;shop=user:*'
```

قاعده `kind:id` یا `kind:*` است؛ غلط‌نوشتن walletd را بالا نمی‌آورد (تا نه گشاده شود نه تنگ).
مسیرِ قدیمیِ `pay.*` (botpay) از این چک رد نمی‌شود؛ با حذفِ آن کنار می‌رود.

## تستِ سرتاسریِ ads با walletd واقعی

`ads/internal/e2e` یک `walletd` واقعی (خودش build می‌کند)، `nats-server` و Postgres را بالا
می‌آورد و یک چرخهٔ کامل را با تنظیمات پیش‌فرضِ ads می‌راند (شارژ، تأیید، تسویه، پرداخت،
کارمزد، برگشت، و رد شدنِ برداشت از خزانه). رجوع `ads/README.md`.

## walletbot (ربات تلگرامِ کیف پول)

Front endِ بدون state: بدون Postgres؛ فقط NATS (به `walletd` و `creator`) و Redis (state گفتگو و توکن‌های تأییدِ یک‌بارمصرف، از `botkit`). کد: `cmd/walletbot`، `internal/botui`. ساخت: `docker build -f wallet/Dockerfile.walletbot -t registry/walletbot:<version> .` از ریشهٔ مخزن (image ساخته نشده؛ pull از Docker Hub ناپایدار بود).

| env | |
|---|---|
| `BOT_TOKEN`، `NATS_URL`، `REDIS_URL`، `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)` | الزامی؛ نبودنشان = بالا نیامدن |
| `NATS_NKEY_SEED` / `NATS_NKEY_SEED_FILE`، `NATS_INBOX_PREFIX` | احرازِ NATS (نقش `walletbot`) |
| `SERVICE_ID` | پیش‌فرض `walletbot` (walletd فقط همین را برای p2p/withdraw می‌پذیرد) |
| `TON_DEPOSIT_ADDRESS` | همان مقدارِ creator؛ خالی = دکمهٔ شارژ می‌گوید فعال نیست |
| `CREATOR_BOT_USERNAME`، `ADS_BOT_USERNAME` | اختیاری؛ خالی = دکمهٔ لینک پنهان |
| `NOTICE_INTERVAL` | هر چند وقت یک‌بار یادآورهای برداشتِ تأییدشده/ردشده از walletd گرفته و به کاربر فرستاده شود (پیش‌فرض `15s`، بین ۱ثانیه و ۱۰دقیقه) |
| `HEALTH_ADDR` (`:8088`)، `TELEGRAM_API_URL` | |

حداقل/کارمزد برداشت و سقف انتقال (هر انتقال، باقی‌ماندهٔ امروز) از `svc.v1.wallet.limits` خوانده می‌شود (بدون cache)؛ اگر خوانده نشود، صفحه می‌گوید «نتوانستیم بخوانیم» و عددی نمی‌سازد و تأیید همچنان کار می‌کند چون مرجع walletd است.

وقتی اپراتور برداشتی را تأیید یا ردّ کند، ربات خودش به کاربر خبر می‌دهد (outbox در walletd؛ حداقل یک‌بار، `WITHDRAW.md` §۶٫۱): مبلغِ رسیده + هش و راهِ بررسی، یا دلیل + برگشتِ مبلغ، با دکمهٔ «برداشت‌های من».

Deep link: فقط `t.me/<walletbot>?start=topup` (شارژ). هر payload دیگری = منوی اصلی.

جریان‌ها: موجودی (TON جدا از اعتبار داخلی)؛ صورت‌حساب (صفحه‌بندی، تاریخ شمسی به وقت تهران)؛ شارژ (مبلغ → `creator.topup` → آدرس + memo در `<code>` + هشدار، فهرستِ `creator.topups`)؛ انتقال (مبلغ → گیرنده با `request_users` یا شناسهٔ عددی → تأیید → `wallet.p2p`، اطلاع به گیرنده best-effort)؛ برداشت (مبلغ → آدرس (اعتبارسنجی `tonaddr`) → کامنت اختیاری → تأیید → `wallet.withdraw.request`؛ فهرست و لغو فقط برای `pending`). هر عملِ پولی: ورودی → صفحهٔ تأیید → توکنِ یک‌بارمصرف → `Redemption.Key` به‌عنوان idempotency key؛ timeout = `Tokens.Restore` و همان کلید.

## walletd refund cap (environment)

| Name | Meaning |
|---|---|
| `REFUND_CAP_MINOR` | optional whole number of nanoton capping one refund; empty keeps the built-in default, a negative or non-numeric value refuses to start |
