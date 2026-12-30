# devstack — پشتهٔ توسعهٔ محلی برای اولین تستِ خریدِ سرتاسری

یک پشتهٔ کامل روی همین ماشین: Postgres، NATS، Redis، یک Telegram جعلی (`faketg`)،
`walletd`، `creatord`، `agentd` و `memberbotd`. هدفش اجرای اولین **خرید واقعی** است: کاربر شارژ
می‌شود، پلن uploader را می‌خرد، creator سرور را انتخاب می‌کند، agentd کانتینر
`inst-<id>` را بالا می‌آورد و پول دقیقاً به اندازهٔ قیمت جابه‌جا می‌شود.

## پیش‌نیازها

- Docker + Compose، Go (همان نسخهٔ سرویس‌ها)، `openssl`
- ایمیج‌های محلی: `postgres:16-alpine`، `nats:2.10-alpine`، `redis:7-alpine`،
  `tecnativa/docker-socket-proxy:0.2`، `gcr.io/distroless/static-debian12:nonroot`
  (هیچ pull ای لازم نیست؛ باینری‌ها روی host ساخته و داخل ایمیج distroless گذاشته می‌شوند)
- پورت‌های آزاد روی `127.0.0.1`: `55450` (postgres) و `54222` (nats)

## اجرا

```sh
scripts/up.sh      # ساخت باینری و ایمیج، infra، migration، سرویس‌ها
scripts/e2e.sh     # خرید سرتاسری؛ باید "E2E PASS" چاپ شود
scripts/down.sh    # پاک‌سازی (compose down -v، کانتینرهای inst-*، DATA_ROOT)
scripts/logs.sh [سرویس|inst]
scripts/probe.sh   # عیب‌یابی: provision مستقیم روی agentd بدون creator
```

رازها یک بار در `devstack/.env` (مود 600) ساخته می‌شوند و در اجرای بعدی تغییر نمی‌کنند.
`bin/`، `env/*.env` و `.env` در git نیستند.

## هر مرحله چه چیزی را ثابت می‌کند

`up.sh`
1. باینری‌ها (از جمله `memberbotd`) با `CGO_ENABLED=0` ساخته می‌شوند و در ایمیج‌های `devstack/*:dev` و `uploader:dev` می‌روند.
2. migrationها (دستی، با ردیابی در جدول `_devstack_migrations`) برای wallet، creator و uploader اجرا می‌شوند؛
   نقش `uploader_login` عضو `uploader_app` است و نه مالک جدول است و نه BYPASSRLS دارد.
3. `ARTIFACT_REF = uploader@sha256:<Id ایمیج>` حساب می‌شود و هم در `ALLOWED_IMAGES` و هم در کاتالوگ creator می‌نشیند.
4. `memberbotd` با توکنِ جعلیِ `MEMBERBOT_TOKEN` (به شکل `<digits>:<secret>`، یک‌بار در `.env` ساخته می‌شود) و
   `TELEGRAM_API_BASE=http://faketg:8080` روی شبکهٔ `platform-products` بالا می‌آید؛ read_only، بدونِ capability و
   بدونِ پورتِ منتشرشده. `CALLER_RATES=ads:50` تا مرحلهٔ ۸ با سهمیهٔ `ads` پرسیده شود.
5. `env/base.env` و `env/uploader.env` را agentd به محصول می‌دهد (میزبان‌ها `postgres`، `nats`، `redis`، `faketg` داخل شبکهٔ `platform-products`).

`e2e.sh`
1. کاتالوگ (محصول، نسخه، پلن ۱ TON) idempotent در دیتابیس creator نوشته می‌شود.
2. تا ۶۰ ثانیه صبر می‌کند تا heartbeat تازهٔ agentd سرور را با همان ایمیج ثبت کند (placement).
3. خزانه (در صورت نیاز) شارژ می‌شود و کاربر ۵ TON می‌گیرد.
4. خرید با `settings` (توکن جعلی) و کلید idempotent ارسال می‌شود.
5. تا ۳ دقیقه تا `completed` پیگیری می‌شود (`failed`/`refused` فوراً شکست است).
6. instance باید `running` دیده شود؛ شناسه، سرور و `admin_url` چاپ می‌شوند.
7. موجودی کاربر دقیقاً به اندازهٔ قیمت کم شده و `system:revenue` همان‌قدر بالا رفته باشد.
8. `member.check`: به‌عنوانِ caller با نامِ `ads` از `memberbotd` چهار سؤال پرسیده می‌شود و یک خط برای هر کدام چاپ می‌شود.
   `faketg` به `getChatMember` از روی شناسه جواب می‌دهد: رقمِ آخرِ `user_id` برابرِ ۳ → `restricted` با `is_member=false`
   (پاسخ: `member=false`، `status=left`)، ۲ → `left`، بقیه (از جمله ۱) → `member`؛ و چتِ `-1009999` خطای
   `member list is inaccessible` می‌دهد (پاسخ: `unverifiable=true`). این مرحله در اجرای دوباره هم اجرا می‌شود،
   حتی وقتی خرید قبلاً انجام شده بوده.

## احرازِ هویتِ NATS (روشن)

`up.sh` با `platform-nats/cmd/natsauth gen -dir nats-auth -servers dev1 -dev` پیکربندی و seed هر نقش را می‌سازد
(idempotent؛ seedها بین اجراها حفظ می‌شوند). `nats-auth/` در git نیست؛ seedها و `env/<نقش>.env` مجوزِ ۰۶۰۰ دارند.
- فقط پوشهٔ `nats-auth/server/` (`nats.conf` و `auth.conf`، کلیدهای عمومی، ۰۶۴۴) فقط‌خواندنی داخل کانتینرِ nats
  مونت می‌شود؛ seedها هرگز مونت نمی‌شوند و هر سرویس نقشِ خودش را با `env_file` می‌گیرد.
- محصول‌ها: `up.sh` دو متغیرِ نقشِ `product` را به `env/base.env` اضافه می‌کند.
- `e2e.sh` با نقشِ `e2e` و `probe.sh` با نقشِ `creator` وصل می‌شود؛ seed چاپ نمی‌شود.
- مرحلهٔ ۹ در e2e مرزها را می‌آزماید: product به `wallet.balance` جواب نمی‌گیرد، روی `member.check` با صفِ
  `member-workers` subscribe نمی‌تواند، `member.check` را می‌پرسد و جواب می‌گیرد، بدونِ کلید وصل نمی‌شود،
  و heartbeat نمی‌تواند منتشر کند. سمتِ server لاگِ `Publish Violation` / `Subscription Violation` / `authentication error` می‌افتد.

## باگ‌هایی که این استک پیدا کرد (رفع‌شده)

- خزانهٔ `system:treasury:TON` اجازهٔ منفی شدن داشت ولی `wallet/internal/policy/payment.go` فقط از حسابِ
  با موجودیِ مثبت برداشت می‌کرد؛ هیچ شارژی از خزانهٔ خالی ممکن نبود. حالا حسابِ `AllowNegative` فقط در
  داراییِ قیمت (TON) باقیِ مبلغ را می‌پوشاند. `e2e` دیگر به دیتابیسِ wallet دست نمی‌زند.
- شناسهٔ instance در creator `inst:<purchase>` است و agentd آن را رد می‌کرد. حالا agentd دونقطه را
  می‌پذیرد و نامِ محلی (container، DNS، پوشهٔ داده) را از hashِ شناسه می‌سازد (`agent.LocalName`).

## عیب‌یابی

- **تغییر ایمیج بعد از rebuild:** هر بار که uploader دوباره ساخته شود `Id` عوض می‌شود. فقط `scripts/up.sh`
  را دوباره اجرا کنید؛ `.env`، کاتالوگ و agentd (`--force-recreate`) به‌روز می‌شوند.
- **پورت اشغال است:** `PG_PORT=... scripts/up.sh` یا `NATS_PORT` را در `.env` عوض کنید.
- **سرور ثبت نمی‌شود (مرحلهٔ ۲):** `docker logs devstack-agentd` را ببینید؛ `allowed_images` باید ۱ باشد و
  `ARTIFACT_REF` در `.env` با `docker image inspect -f '{{.Id}}' uploader:dev` یکی باشد.
- **خرید گیر کرده:** `docker logs devstack-creatord | grep "did not advance"` علت را نشان می‌دهد.
- **instance بالا نمی‌آید:** `scripts/logs.sh inst` (uploaderd روی `getMe` می‌ایستد؛ `docker logs devstack-faketg`
  فقط نام متدها را نشان می‌دهد).
- **memberbotd جواب نمی‌دهد (مرحلهٔ ۸):** `docker logs devstack-memberbotd`؛ باید `telegram accepted the bot token` ببینید.
  اگر `getMe` رد شود (۴۰۱) پراسس خارج می‌شود؛ `MEMBERBOT_TOKEN` در `.env` باید `<digits>:<secret>` باشد. برای دیدنِ هر check:
  `LOG_LEVEL=debug` را به environmentِ سرویس بدهید.
- **shell آلوده:** `.env` قدیمی export‌شده در shell والد؛ اسکریپت‌ها `POSTGRES_DSN`، `NATS_URL` و … را unset می‌کنند.
- distroless شل ندارد؛ سلامت سرویس‌ها از یک کانتینر موقت روی شبکهٔ `platform-products` با `wget` بررسی می‌شود.

## دامنهٔ اختصاصی (مرحلهٔ ۱۰ در e2e)

سه جزء تازه، همه فقط برای تست: `edged` (با `ACME_MODE=local`، فقط روی `127.0.0.1:58443`/`58080`)،
`fakedns` (`cmd/fakedns`: DNS اختیاری برای TXT/CNAME/A از `dns/zone.json` که e2e بازنویسی می‌کند) و
`webprobe` (`cmd/webprobe`: محصول آزمایشی؛ صفحهٔ عمومی روی `:8082`، صفحهٔ ادمین روی `:8081` که هرگز نباید از edge دیده شود).

- شبکهٔ جدا `platform-dns` (`10.99.53.0/24`): `fakedns`=`.2`، `edged`=`.3` (= `EDGE_IPS`)، و creatord. آدرس‌های پویا از `.128/25` می‌آیند.
  creator با `DNS_RESOLVERS=10.99.53.2:53` فقط از fakedns می‌پرسد؛ `BOTS_DOMAIN=bots.test`، `EDGE_TARGET=edge.bots.test`.
- زمان‌ها: `DOMAIN_RECHECK=20s`، `DOMAIN_PENDING_RECHECK=10s`، `DANGLING_GRACE=120s` (در `.env` قابل تغییر). `DOMAIN_SALT` یک‌بار در `.env` ساخته می‌شود.
- دامنهٔ مشتری در تست `shop.customer-e2e.com` است، نه `.test`: creator پسوندهای رزروشده را رد می‌کند.
- edge به محصول `Host` = آدرسِ upstream می‌دهد و نامِ اصلی را در `Forwarded: host=` می‌گذارد؛ تست همان را می‌سنجد.
- مرحلهٔ ۱۰: خرید webprobe برای کاربر دوم، مسیر پیش‌فرض از edge، `domain.add/verify`، نوشتن DNS، گواهی on-demand از CAِ محلی،
  لینکِ قدیمی، نرسیدن به پورت ادمین، host ناشناس، `dangling` و `domain.remove`. قواعد دامنهٔ اصلی (`0008`) هم سنجیده می‌شود:
  - دامنهٔ تازه‌فعال‌شده خودبه‌خود canonical نمی‌شود؛ تا `domain.main` نزده‌ایم `public_url` همان پیش‌فرض می‌ماند و container
    restart نمی‌شود. بعد از `domain.main` روی دامنهٔ اختصاصی: restart، `public_url` و `/link` روی آن.
  - `domain.main` روی host در حالت `pending` رد می‌شود (`not_active`).
  - CNAME دامنهٔ انتخاب‌شده که برود: canonical پیش‌فرض می‌شود (restart) ولی `preferred` می‌ماند؛ با برگشتِ CNAME خودکار برمی‌گردد
    (restart). سپس `domain.main` روی host پیش‌فرض، و حذفِ دامنهٔ انتخاب‌شده که پیش‌فرض را دوباره canonical می‌کند.
  - سقف پلن: پلن webprobe با `max_domains=2` (فهرست `limit/used`، سومی `domain_limit`) و پلن `plan-webprobe-nodomain` با
    `max_domains=0` (خرید با کاربر سوم `900000003`، `domain.add` ← `plan_no_domains`)؛ کاتالوگ هر دو را نشان می‌دهد.
  - اجرای دوباره امن است: ابتدا دامنه‌های بازمانده حذف می‌شوند و در پایان دامنهٔ pending هم برداشته می‌شود.
- `up.sh` مایگریشن‌ها را با جدول `_devstack_migrations` فقط یک‌بار اجرا می‌کند؛ `0008_domain_preference.sql` هم خودکار اعمال می‌شود.
  نقش `e2e` در NATS باید `svc.v1.creator.domain.main` را داشته باشد (از `natsauth gen` در `up.sh`).

## پنلِ وب (`paneld`)

`scripts/up.sh` پنل را هم بالا می‌آورد، روی `http://127.0.0.1:58090`. ورودِ پنل ویجتِ
تلگرام است که روی `127.0.0.1` کار نمی‌کند؛ `scripts/login-url.sh` همان امضایی را که
تلگرام بعد از ورود می‌فرستد با توکنِ رباتِ hubِ آزمایشی می‌سازد و یک لینکِ ورود چاپ
می‌کند (پیش‌فرض: کاربرِ `900000001` که اپراتور هم هست؛ کاربرِ دیگر:
`scripts/login-url.sh 900000002 Ali`). لینک مثلِ ورودِ واقعی منقضی می‌شود. کلیدِ
عمومیِ پنل (`PRODUCT_PLATFORM_KEY`) از همین جا به agentd داده می‌شود تا پنلِ هر ربات
هویتِ امضاشدهٔ hub را بپذیرد — فقط برای رباتی که **بعد از** این تنظیم ساخته شده.

## Automatic TON deposits (مرحلهٔ ۱۱ در e2e)

`faketon` (`cmd/faketon`) یک ایندکسرِ جعلیِ TON با شکلِ toncenter v3 است؛ `creatord` با
`TON_DEPOSIT_ADDRESS` (آدرسِ testnet)، `TON_NETWORK=testnet` و `TON_API_BASE=http://faketon:8080/api/v3` به آن وصل می‌شود
(`TON_POLL_INTERVAL=2s`، `TON_CONFIRM_AFTER=1s`). پورتِ ادمین فقط روی `127.0.0.1:58091` (`FAKETON_PORT`).
مرحلهٔ ۱۱: کاربر top-up می‌سازد، تراکنش با memo واقعیِ `TP-XXXXXXXX` (۸ کاراکتر Crockford) روی زنجیرِ جعلی گذاشته می‌شود و موجودی بدونِ
اقدامِ اپراتور بالا می‌رود؛ پرداختِ دوباره، کم‌پرداخت، بدونِ memo، memo ناشناس و bounced اعتبار نمی‌گیرند.
شارژِ خودکار از حسابِ `chain:ton` (party: `external:ton`) برمی‌دارد، نه از خزانه؛ مرحلهٔ A این را
می‌سنجد (`chain:ton` دقیقاً ۲ TON پایین می‌آید). `faketon` علاوه بر تراکنش‌ها `GET /api/v3/addressInformation`
را هم دارد (موجودی = جمعِ واریزها منهای `FEE_NANO`=۰٫۰۰۱ TON برای هر واریز) و `POST /_admin/balance`
(`{"balance":"0"}` موجودی را اجباری می‌کند، `{"reset":true}` برمی‌گرداند). `creatord` با
`TON_RECONCILE_INTERVAL=3s` موجودیِ آدرس را با دفتر مقایسه می‌کند: مرحلهٔ E تفاوتِ داخلِ حدِ مجاز و مرحلهٔ F
(زنجیره = ۰ ولی دفتر ۲ TON بدهکار) را باید `shortfall` گزارش کند؛ مرحلهٔ G زنجیره را برمی‌گرداند تا اجرای
دوباره روی همان استک سالم شروع شود. فهرستِ واریزهای تطبیق‌نیافته در پنل: تبِ «واریزهای تطبیق‌نیافته» در
`#/admin/topups`.

طراحی و منابع: `wallet/TONWATCH.md`.

## سه ربات تلگرام (`scripts/e2e-bots.sh`)

`walletbot`، `creatorbot` و `adsbot` (و `adsd`) هم در استک بالا می‌آیند، با نقش‌های NATS که `natsauth` ساخته (`walletbot`، `creatorbot`، `adsbot`، `ads`)،
Redis (db 1/2/3) و توکن‌های جعلیِ جدا (`WALLETBOT_TOKEN` … در `.env`). فقط تلگرام و TON جعلی‌اند.
`TON_DEPOSIT_ADDRESS` یک آدرسِ mainnet است (`UQB9fI…`، همان حسابی که faketon می‌دهد) و **creator، walletbot و پنل** همه همین را می‌گیرند؛
walletbot (مثل ولت) آدرسِ testnet را رد می‌کند، برای همین `TON_NETWORK=mainnet`.

`faketg` حالا یک تلگرامِ کوچک است: چند ربات (`FAKETG_BOTS=username=token,…`)، تاریخچهٔ هر چت، `getUpdates` واقعی با offset، و
خطاهایی که ربات‌ها واقعاً می‌خورند (HTML نامعتبر، متن > ۴۰۹۶، `callback_data` > ۶۴ بایت، «message is not modified»، پیامِ ناموجود،
۴۰۱ برای توکن باطل، ۴۰۳ برای کاربری که ربات را بلاک کرده). API کنترل (`127.0.0.1:58092`، فقط تست) برای نقشِ کاربر:
`POST /_ctl/{bot}/say|press|share|block`, `GET /_ctl/{bot}/chat/{user}`, `POST /_ctl/bots` (ثبتِ ربات یا توکنِ باطل).
`press` با `force` دکمهٔ کهنه (دوبار کلیک) و با `chat_id` فشارِ کاربرِ دیگر در چتِ دیگری را می‌فرستد.

`scripts/e2e-bots.sh [-only wallet,creator,ads,nats]` (بعد از `up.sh` و `e2e.sh`؛ کاتالوگ را e2e می‌سازد): هر سناریو یک کاربرِ واقعی پشتِ faketg است و
هم روی حرفِ ربات و هم روی دفتر/دیتابیس assert می‌کند؛ عملیاتِ اپراتور از API وب‌پنل (با ورودِ امضاشده) انجام می‌شود. `nats`: نقشِ هر ربات روی
subjectهای ادمین و `transfer/pay/hold/capture/release` توسطِ خودِ سرور رد می‌شود. ظرفیتِ agentd برای این سناریوها ۱۲ است.

## ارتقای نسخه (`scripts/e2e-upgrade.sh`)

مسیرِ ارتقای نسخهٔ instanceهای در حال اجرا (`agentmanager/UPGRADE.md`) روی همین استکِ واقعی: rolloutهای واقعیِ creator از NATS، agentd واقعی روی Docker واقعی
(از راهِ `docker-socket-proxy`)، و job مهاجرتِ واقعیِ `uploaderd migrate`. هر سناریو یک خطِ `PASS`/`FAIL` چاپ می‌کند و آخرش `E2E-UPGRADE PASS`؛ هر شکست exit غیرصفر.
بعد از `up.sh` اجرا کنید؛ حدودِ ۴–۶ دقیقه طول می‌کشد و قابلِ تکرار است (instanceهای تست یک‌بار خریده می‌شوند و هر اجرا به `1.0.0` برمی‌گردند).

- `up.sh` حالا schemaی uploader را با runner می‌سازد، نه psql: نقشِ `uploader_owner` (مالکِ schema، فقط job) + `uploader_login` (runtime)، فایلِ `env/uploader.migrate.env`
  (`PRODUCT_MIGRATE_DSN`)، و روی دیتابیسی که حلقهٔ قدیمیِ psql ساخته بود یک‌بار `baseline --through 0014`. دیتابیسِ تازه را خودِ runner کامل می‌سازد.
  پارامترهای دروازهٔ سلامت در compose کوتاه‌اند (`UPGRADE_MONITOR=45s`، `UPGRADE_STABLE=8s`)؛ معنا همان است (پنجرهٔ پیاپیِ سالم داخل پنجرهٔ کل)، فقط ساعت کوتاه‌تر است.
  `ALLOWED_IMAGES_FILE=env/allowed-images.txt` با `SIGHUP` دوباره خوانده می‌شود (restart لازم نیست).
- `scripts/upgrade-images.sh` (خودِ `e2e-upgrade.sh` صدایش می‌زند): `uploader:dev-next` (همان کد + رشتهٔ نسخه + یک migrationِ expand-only، `0015`، فقط داخل یک
  `go build -overlay`؛ در repo نیست)، `uploader:dev-badmig` (+ `0016` که تا وقتی جدولِ `e2e_migration_blocker` هست خطا می‌دهد)، و سه imageِ `brokenprobe`
  (`exit78` / `never` / `die`، از `agentmanager/internal/agent/testdata/probe`). refها در `.env`، allowlist با SIGHUP.
- دو محصولِ فیکسچر (`uptest` برای کارهای تک‌instance، `upfleet` برای rolloutهای ناوگان) تا یک rolloutِ ناوگان به instanceهای تستِ دیگر دست نزند؛ `up.sh` فایل‌های envشان را کپی می‌کند.

سناریوها: a) ارتقای یک instance با migration (job یک‌بار، داده سر جاش، `-prev` پاک)؛ e) rollback دستی؛ b) سه imageِ خراب (`config_invalid`، `unhealthy`، `crash_loop`) → rollback،
rollout با اولین شکست pause، `-failed` متوقف می‌ماند؛ c) `docker kill devstack-agentd` وسطِ پنجرهٔ سلامت، و یک watcher هر ۲۵۰ms در کلِ اجرا که هرگز دو containerِ در حال اجرا
برای یک instance نباشد؛ f) migrationِ شکست‌خورده → containerها دست‌نخورده، rollout paused، رفعِ علت + `prepare` دوباره + resume؛ g) `POST /containers/{id}/rename` از راهِ proxy (۲۰۴) و رد شدنِ exec/info (۴۰۳).
سناریوی «تمدید» نیست: تمدید دیگر نسخه را عوض نمی‌کند (تصمیمِ مالک ۲۰۲۶-۱۱-۱۱).

نکتهٔ عملیاتی: `up.sh` دیگر `faketon` را `--force-recreate` نمی‌کند (balanceِ زنجیره در حافظه است و دفترِ creator از آن بیشتر عمر می‌کند؛ با faketonِ تازه e2e مرحلهٔ ۱۱ «shortfall» می‌دهد)،
و `docker kill -s HUP nats` را فقط بعد از healthy شدنِ nats می‌فرستد (HUP پیش از نصبِ handler سرور را با exit 255 می‌کشت و استک بی‌NATS می‌ماند).
