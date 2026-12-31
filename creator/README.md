# creator

پلتفرمی که محصولاتی را که تیم می‌سازد اجاره می‌دهد.

Creator یک bot builder عمومی نیست که کاربر محصولِ خودش را در آن بنویسد
(`CB-00`). محصول‌ها را تیم می‌سازد؛ creator آن‌ها را می‌فروشد و چرخهٔ عمرشان را
اداره می‌کند.

## زنجیره

```
Product → ProductVersion → Plan → Purchase → Subscription → Instance → Placement
```

هر حلقه دلیل دارد:

- **Product** خودِ چیز است: «ربات آپلودر».
- **ProductVersion** یک buildِ مشخص از آن، پین‌شده به یک artifactِ تأییدشده در
  image registry. subscription نسخه‌ای را که با آن فروخته شده به یاد دارد، پس
  انتشار v2 چیزی را که مشتریِ فعلی اجرا می‌کند بی‌صدا عوض نمی‌کند.
- **Plan** یک راهِ خریدنِ یک محصول: یک قیمت و یک دوره. قیمتِ منتشرشده **هرگز
  در جا ویرایش نمی‌شود** — تغییر قیمت یعنی پلنِ قدیم archive و پلنِ جدید. این
  را دیتابیس با trigger enforce می‌کند، نه یک قرارداد شفاهی.

## خرید دومرحله‌ای

دو سیستم درگیرند که نمی‌توانند با هم commit کنند: ولت که پول را نگه می‌دارد، و
agentmanager که container را بالا می‌آورد. هر ترتیبی از «کسر کن» و «بساز» یک
پنجره دارد که یکی اتفاق افتاده و دیگری نه — یا مشتری برای رباتی که هرگز بالا
نیامد پول داده، یا رباتی دارد که پولش را نداده.

hold آن پنجره را می‌بندد:

```
requested ──hold──→ held ──provision──→ provisioning ──capture──→ completed
     │                 │                      │
     └──refused        └──release──→ failed ←─┘
```

پول بلافاصله از موجودیِ قابل‌خرجِ خریدار بیرون می‌رود، پس نمی‌تواند دوباره خرج
شود؛ ولی تا وقتی instance واقعاً بالا نیامده به پلتفرم نمی‌رسد. اگر provision
شکست بخورد، hold آزاد می‌شود و خریدار سرِ جای اولش است. **هیچ‌وقت بابت سرویسی
که وجود ندارد پولی گرفته نمی‌شود.**

### چرا resume امن است

saga ای که از مرزِ پراسس رد می‌شود قطع خواهد شد — redeploy، پاسخِ گم‌شدهٔ NATS،
restart. پس هر قدم ذخیره می‌شود و از هر نقطه قابل ازسرگیری است.

چیزی که ازسرگیری را **امن** می‌کند این است که هر دستوری که به ولت می‌رود کلیدی
دارد که از شناسهٔ خرید مشتق شده، نه یک کلیدِ تصادفی:

```go
func (p Purchase) HoldKey() string { return "purchase:" + string(p.ID) + ":hold" }
```

sagaِ ازسرگرفته‌شده دستورِ بایت‌به‌بایت یکسان را دوباره می‌فرستد، ولت کلید را
می‌شناسد و **پاسخِ اولش را replay می‌کند به‌جای اینکه دوباره کسر کند**. این دو
تکه برای هم طراحی شده‌اند: replay در ولت وجود دارد تا این saga بتواند به این
سادگی فقط retry کند.

## چه چیزی creator تصمیم نمی‌گیرد

| مالکِ | تصمیم |
|---|---|
| ولت | موجودی، ledger، اینکه آیا پول هست یا نه |
| agentmanager | pull کردنِ image، شروعِ container، limitِ رم، network، volume |
| image-registry | اینکه یک artifact تأییدشده هست یا نه |

creator می‌گوید «این instance باید روی آن سرور در حالِ اجرا باشد». هیچ تصمیمِ
Docker ای نمی‌گیرد (`CB-03`) و هیچ‌وقت به دیتابیسِ ولت دست نمی‌زند (`G-10`).

این مرز در کد هم هست: `purchase.Wallet` و `purchase.Provisioner` اینترفیس‌هایی
هستند که **مصرف‌کننده** اعلام کرده. هیچ‌کدام از دو ماژول دیگری را import نمی‌کند.

## بسته‌ها

| بسته | کار |
|---|---|
| `catalog` | Product، ProductVersion، Plan، Term، Offer |
| `purchase` | sagaِ دومرحله‌ای، کلیدهای قطعی، تشخیصِ خریدِ گیرکرده |
| `subscription` | دورهٔ مدت‌دار، تمدید، مهلت، لغو |
| `instance` | حالتِ مطلوب در برابرِ حالتِ مشاهده‌شده، سلامت |
| `placement` | انتخابِ سرور — حسابِ خالص، بدونِ I/O |

همه خالص‌اند: بدونِ دیتابیس، بدونِ شبکه، بدونِ ساعتی که خودشان نساخته باشند.
همین قابلِ تستشان کرده.

## ثابت‌ها در دیتابیس

مثلِ ولت، قواعدی که نباید شکسته شوند در schema زندگی می‌کنند نه فقط در Go.
۱۸ نوع نوشتنِ نامعتبر رد می‌شوند، از جمله:

- پلنِ با قیمتِ صفر یا منفی، یا قیمتِ بدونِ دارایی
- ویرایشِ قیمتِ منتشرشده در جا
- پلنی که نسخهٔ محصولِ دیگری را می‌فروشد
- خریدِ completed بدونِ subscription — مشتری‌ای که پول داده و چیزی ندارد
- **دو خریدِ هم‌زمانِ یک پلن توسطِ یک کاربر** — یک double-tap که دو hold باز کند
- دو instanceِ زنده برای یک subscription — دو container که یکی صورت‌حساب می‌شود
- مهلتی که قبل از پایانِ دوره تمام شود

```sh
psql -d creator -f migrations/0001_creator.sql
psql -d creator -f migrations/0002_placement.sql
psql -d creator -f migrations/0003_pending_slots.sql
psql -d creator -f migrations/0004_console.sql
psql -d creator -f migrations/0005_server_images.sql
psql -d creator -f migrations/0006_placement_needs.sql
psql -d creator -f migrations/0007_domains.sql
psql -d creator -f migrations/0008_domain_preference.sql
# 0009–0012: ton_deposits، memo، crediting، ton_reconciliations
psql -d creator -f migrations/0013_one_bot_one_instance.sql
psql -d creator -f migrations/0014_instance_notices.sql
psql -d creator -f migrations/0015_topup_notices.sql
# 0016: memoِ کوتاهِ شارژ «TP-XXXXXXXX»؛ ردیف‌های قدیمیِ TP-<uuid> دست‌نخورده می‌مانند
psql -d creator -f migrations/0016_topup_short_memo.sql
# 0017: ارتقای نسخه — rollouts، rollout_items، version_migrations، upgrade_notices + دروازهٔ انتشار
psql -d creator -f migrations/0017_upgrades.sql
# 0024: instances.public_id (uuid) — the only name a customer is shown; 0018–0025 likewise in order
psql -d creator -v ON_ERROR_STOP=1 -f migrations/invariants_test.sql
```

`0007_domains.sql` جدولِ `instance_domains` و ستون‌های `instances.public_upstream`،
`reconfigure_seq`، `reconfigure_acked` را اضافه می‌کند (بخشِ «دامنه‌ها» پایین). فقط افزایشی است.

`0008_domain_preference.sql` ستونِ `instance_domains.preferred` (آدرسِ اصلی که مالک انتخاب
کرده؛ حداکثر یکی برای هر instance، با ایندکسِ یکتای جزئی) و `plans.max_domains` (سقفِ دامنهٔ
هر پلن؛ `NULL` یعنی `DOMAINS_PER_INSTANCE`) را اضافه می‌کند. فقط افزایشی است. سطرهای موجود:
دامنهٔ مشتریِ canonicalِ فعلی `preferred` می‌شود تا هیچ رباتِ زنده‌ای به‌خاطرِ migration آدرس
عوض نکند؛ هر instanceِ دیگر زیردامنهٔ پیش‌فرضش را `preferred` می‌گیرد.

`0002_placement.sql` سرورِ انتخاب‌شده را روی خودِ خرید ثبت می‌کند. دلیلش این
است که امنیتِ saga به این بند است که یک مرحلهٔ از سر گرفته‌شده **همان**
درخواستِ قبلی را دوباره بفرستد. کلیدهای ولت از روی شناسهٔ خرید ساخته می‌شوند
تا همین تضمین را بدهند، ولی درخواستِ provision این‌طور نبود: سرورش از
placement می‌آمد، و placement که یک دقیقه بعد دوباره اجرا شود می‌تواند به‌درستی
ماشینِ دیگری را جواب بدهد. آن وقت یک خرید، دو container روی دو سرور — که هیچ‌کس
بابتش پول نمی‌دهد و هیچ‌چیز جمعش نمی‌کند.

## `saga` — بردنِ یک خرید تا آخر

یک خرید در یک سرویس پول خرج می‌کند و در سرویسِ دیگری چیزی می‌سازد، و هیچ
تراکنشی این دو را در بر نمی‌گیرد. آنچه هست یک ماشینِ حالت است که هر قدمش امن
است که تکرار شود، و حلقه‌ای که مدام از هر خریدِ ناتمام می‌پرسد بعدی چیست.

**هر command کلیدی دارد که از شناسهٔ خرید مشتق شده** — `HoldKey`، `CaptureKey`،
`ReleaseKey`، `ProvisionKey`، و همچنین `InstanceID` و `SubscriptionID`. هیچ‌کدام
تصادفی ساخته نمی‌شوند. اگر می‌شدند، یک runner که بین فرستادنِ یک command و ثبتِ
اینکه فرستاده مرده باشد، سرِ resume دوباره از خریدار پول می‌گرفت.

**حالت قبل از commandی که مجازش می‌کند نوشته می‌شود.** رفتن به provisioning
سرور را pin می‌کند و *بعد* درخواست بیرون می‌رود. ترتیبِ برعکس یعنی یک crash در
وسط، placement را گم می‌کند و runnerِ از سر گرفته‌شده می‌تواند به‌درستی ماشینِ
دیگری انتخاب کند. نتیجه‌اش این است که خریدی می‌تواند در provisioning باشد بدونِ
اینکه هیچ درخواستی رفته باشد — که با فرستادنِ دوبارهٔ همان درخواست حل می‌شود:
idempotent است، و فرستادنِ چیزی که قبلاً رسیده یک round trip خرج دارد، در حالی
که نفرستادنش یک خرید را از مشتری می‌گیرد.

**abandon اول release می‌کند، بعد teardown.** release هم پول را برمی‌گرداند و هم
*ثابت می‌کند* این خرید پرداخت نشده. runnerی که اول container را پاک می‌کرد، روی
holdی که معلوم می‌شود capture شده بوده، پولِ کسی را گرفته و بعد چیزی را که خریده
حذف کرده بود.

## کنسولِ مشتری و اپراتور — `svc.v1.creator.*`

`internal/api` قراردادِ `creator/v1` را جواب می‌دهد و `cmd/creatord` آن را
روی NATS می‌نشاند (همان الگوی walletd: handler هیچ NATSی نمی‌شناسد).

| subject | کیست | چه می‌کند |
|---|---|---|
| `catalog` | hub | ویترین: محصول‌های زنده با پلن‌های زنده و نسخه‌ای که هر پلن امروز می‌فروشد؛ `platform_slots` هر پلن (رایگان → ۱) |
| `purchase` | hub | خریدِ یک دوره برای `user:<id>`: عنوان، یوزرنیم، تنظیماتِ محصول (توکن) که **مهروموم‌شده** ذخیره می‌شود؛ `key` برای idempotency. جواب همان لحظه `held` یا `refused` است |
| `purchases`, `instances`, `instance` | hub | فهرست‌های یک نفر؛ instance برای غیرِ مالک «not found» است |
| `renew` | hub | یک دورهٔ دیگر روی اشتراکِ instance؛ نسخه به آنچه پلن امروز می‌فروشد می‌رود |
| `renewal.cancel`, `renewal.resume` | hub (فقط مالک؛ `user` الزامی) | «تمدید نشود» / برگشت از آن؛ جواب همان `Instance` است. جزئیات پایین |
| `instance.versions`, `instance.version.set` | hub و creatorbot (فقط مالک؛ `user` الزامی) | فهرستِ نسخه‌ها با «نصب‌شدنی؟ + دلیل» و تغییرِ نسخهٔ ربات (بالا یا پایین)؛ جواب `InstanceVersions`. جزئیات: «نسخه‌ی انتخابیِ مشتری» |
| `topup`, `topups` | hub | درخواستِ شارژ (بدون درگاه: اپراتور تأیید می‌کند) |
| `admin.stats`, `admin.instances`, `admin.purchases`, `admin.servers` | اپراتور | داشبورد و فهرست‌های کلِ پلتفرم؛ `admin.instances` و `admin.purchases` فیلتر (`query`، `status`) و صفحه‌بندی دارند |
| `admin.topups`, `admin.topup.decide` | اپراتور | `admin.topups`: `limit`/`offset` (پیش‌فرض ۵۰، سقف ۲۰۰)، `query` روی شناسهٔ کاربر، reference و memo (`TP-XXXXXXXX`؛ ۸ کاراکتر Crockford base32، یا `TP-<uuid>` در ردیف‌های قدیمی)، `pending_only`؛ | تأییدِ شارژ (اپراتور، یا خودکار توسط deposit watcher، رجوع wallet/TONWATCH.md) = `wallet.transfer` از `TREASURY_ACCOUNT` به کاربر با کلیدِ `topup:<id>`، **بعد** ثبتِ تصمیم |
| `admin.instance.slots` | اپراتور | چند دکمهٔ عضویت پلتفرم روی این ربات اجاره می‌کند — **فقط روی رایگان** (زیرِ ۱ نمی‌رود)؛ روی پولی `renter_decides`: ادمینِ ربات در پنلِ خودش اجازه می‌دهد |

**لغو و ازسرگیریِ تمدید.** `renewal.cancel` فقط `cancelled_at` را می‌گذارد
(شرطِ `cancelled_at is null`، پس لغوِ دوباره زمانِ اول را نگه می‌دارد و خطا نیست). ربات تا
پایانِ دورهٔ پرداخت‌شده + مهلت می‌ماند (`subscription.StateAt`: لغو یعنی «تمدید نکن»، نه
«همین حالا قطع کن»)؛ runnerِ تمدید (`DueForRenewal`: `cancelled_at is null`) آن را برنمی‌دارد.
پلنِ غیرقابل‌تمدید را می‌شود لغو کرد. بعد از پایانِ مهلت (یا instanceِ حذف‌شده) لغو
`failed_precondition/term_over` است. `renewal.resume` `cancelled_at` را فقط تا قبل از
`expires_at` پاک می‌کند (شرط داخلِ همان UPDATE)؛ بعد از آن `term_over` و راهش خریدِ تمدید است؛
روی پلنِ غیرقابل‌تمدید `not_renewable`. ازسرگیریِ اشتراکِ لغونشده بی‌اثر است. غیرمالک: `not_found`.

**فیلترِ فهرست‌های اپراتور.** `query` جست‌وجوی «شامل» و بی‌توجه به حروف است
(`ILIKE` با پارامتر؛ `%` و `_` و `\` در ورودی تحت‌اللفظی‌اند). instances: عنوان، یوزرنیم،
شناسهٔ مالک، شناسهٔ instance، عنوانِ پلن. purchases: شناسهٔ خرید، مالک، عنوان، یوزرنیم،
شناسهٔ instance، عنوانِ پلن. `status`: برای instances یکی از `healthy|starting|unhealthy|unknown|stopped`
(عبارتِ SQLِ `CASE` معادلِ `instance.Health` + `api.health`؛ تستی همهٔ ترکیب‌های
desired×observed×سنِ گزارش را با viewِ Go مقایسه می‌کند)، برای purchases وضعیتِ خرید؛ مقدارِ
ناشناخته `invalid_argument`. `total` پس از فیلتر است. چون `TopupList` در قرارداد فیلد `total`
ندارد، `admin.topups` فقط صفحه را برمی‌گرداند (تا صفحهٔ کوتاه ورق بزنید). ایندکس اضافه نشد:
جست‌وجوی substring با B-tree کمکی نمی‌کند و حجمِ این جدول‌ها کوچک است.

احراز: `Caller` سرویس با HMACِ `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)` (`internal/auth`)؛
`bot_*` رد می‌شود؛ subjectهای admin فقط برای `OPERATOR_SERVICES`.

### agentmanager و fleet

`internal/agentclient` قراردادِ `agent/v1` را پیاده می‌کند
(`purchase.Provisioner`): `provision`/`teardown`/`status` به
`svc.v1.agent.<server>.*` با کلید. `internal/fleet` ضربانِ agentها را به
سطر تبدیل می‌کند (سرور با ساعتِ creator، instance با ساعتِ agent، `admin_url`
از گزارش) و اشتراک‌های تمام‌شده را پایین می‌آورد (اول teardownِ کلیددار، بعد
`desired=removed`؛ ترتیبِ برعکس container را از چشمِ پاسِ بعدی پنهان می‌کرد).

### `creatord`

| متغیر | چیست |
|---|---|
| `POSTGRES_DSN`, `NATS_URL` | لازم |
| `NATS_NKEY_SEED` | seedِ NKeyِ نقشِ این سرویس (`SU…`)؛ **secret**، هرگز لاگ یا commit نشود. seedِ بدشکل = سرویس بالا نمی‌آید |
| `NATS_NKEY_SEED_FILE` | به‌جای seed: مسیرِ فایلی که seed در آن است (فقط یکی از این دو) |
| `NATS_INBOX_PREFIX` | پیشوندِ پاسخ‌های این نقش، مثلاً `_INBOX.<نقش>`؛ `platform-nats/cmd/natsauth` همراهِ seed می‌نویسد |
| `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)`, `SERVICE_ID` (`creator`) | کلیدِ خودش برای ولت و agentها، و تأییدِ callerها |
| `OPERATOR_SERVICES` (`panel,ads`) | سرویس‌هایی که subjectهای admin را می‌بینند (ads برای پرسیدنِ مالک و پلنِ هر ربات) |
| `SETTINGS_KEY` | ۳۲ بایت base64؛ بدونش خریدِ با تنظیمات رد می‌شود (G-32) |
| `REVENUE_ACCOUNT` (`system:revenue`), `TREASURY_ACCOUNT` (`system:treasury`) | مقصدِ capture و مبدأِ شارژ |
| `PLACEMENT_REGION`, `PLACEMENT_MEMORY_MB` (256) | نیازمندی‌های placement |
| `SWEEP_EVERY` (5s), `RECONCILE_EVERY` (1m), `STUCK_AFTER` (15m), `MAX_SILENCE` (1m) | حلقه‌ها |
| `HEALTH_ADDR` (`:8088`) | `/healthz`, `/readyz` |
| `ROLLOUT_EVERY` (3s) | دورهٔ runnerِ ارتقا (`internal/rollout`)؛ `0` = خاموش (rolloutها ثبت می‌شوند ولی هیچ آیتمی شروع یا تمام نمی‌شود) |
| `FIX_CATCHUP_EVERY` (30s), `FIX_BATCH_SIZE` (5، ۱ تا ۵۰) | نصب خودکار نسخه‌های رفع اشکال (مهاجرت ۰۰۳۲): فاصلهٔ بررسی رباتهای جامانده و اندازهٔ هر دسته |
| `OPERATOR_USER_IDS` (خالی) | شناسهٔ تلگرام اپراتورها: رباتهای خودشان اول به‌روز می‌شوند و خبر شکست نصب رفع اشکال به آنها می‌رسد؛ خالی = بدون این دو |
| `ROLLOUT_ITEM_RESEND` (30s), `ROLLOUT_ITEM_DEADLINE` (10m) | آیتمِ بی‌گزارش: فرمان با **همان کلید** دوباره فرستاده می‌شود؛ بعد از مهلت `status` مستقیم و در نهایت `failed(agent_silent / server_unreachable)` |
| `ROLLOUT_JOB_RESEND` (30s), `ROLLOUT_JOB_DEADLINE` (20m) | همان برای jobِ migration |
| `UPGRADE_NOTICE_INTERVAL` (30s) | اعلانِ «نسخهٔ ربات عوض شد / نصب نشد / به‌روزرسانی امنیتی» و «نسخهٔ تازه آمد» به مشتری (با `CREATOR_BOT_TOKEN`)؛ `0` = خاموش |
| `VERSION_CHANGES_PER_DAY` (5) | سقفِ تغییرِ نسخه توسط مالک برای هر ربات در ۲۴ ساعت (R7)؛ عددِ ۱ تا ۱۰۰۰ |
| `BOTS_DOMAIN` | دامنهٔ ثبت‌شدهٔ ربات‌ها، **جدا** از دامنهٔ پنل. **خالی = کلِ قابلیتِ دامنه خاموش**: نه زیردامنهٔ پیش‌فرض، نه `PublicURL`، و `domain.add` با `failed_precondition` رد می‌شود (در لاگِ شروع هم نوشته می‌شود) |
| `EDGE_TARGET` (`edge.<BOTS_DOMAIN>`), `EDGE_IPS` | هدفِ CNAME که مشتری می‌گذارد؛ و IPهایی که ریشهٔ دامنه (A/AAAA) می‌تواند داشته باشد |
| `PANEL_DOMAIN` | اختیاری؛ دامنهٔ مشتری نباید برابر یا زیرِ آن باشد. `BOTS_DOMAIN` هم نباید با آن هم‌پوشانی داشته باشد (راه‌اندازی رد می‌شود) |
| `DNS_RESOLVERS` | فهرستِ `host:port` با کاما؛ **همه‌ٔ** resolverهای در دسترس باید هم‌نظر باشند. خالی = resolverِ سیستم |
| `DOMAIN_RECHECK` (6h), `DOMAIN_PENDING_RECHECK` (10m) | هر چند وقت یک دامنهٔ `active` دوباره تأیید شود؛ و هر چند وقت یک `pending/verified/dangling` دوباره سنجیده شود |
| `DANGLING_GRACE` (72h), `DOMAIN_PENDING_TTL` (7d) | مهلتِ `dangling` تا حذف؛ و سنِ بیشینهٔ `pending/verified` |
| `DOMAINS_PER_INSTANCE` (3) | سقفِ دامنهٔ مشتری برای هر ربات، **فقط برای پلنی که `max_domains` ندارد (`NULL`)**؛ پلنی که عدد دارد همان را می‌گیرد |
| `DOMAIN_PRODUCTS` (`vpn`) | اسلاگِ محصول‌هایی که صفحهٔ عمومیِ وب دارند؛ فقط ربات‌های این‌ها زیردامنه و «آدرس و دامنه» دارند. با کاما؛ خالی = پیش‌فرض |
| `EDGE_SERVICES` (`edge`) | سرویس‌هایی که `edge.allow`/`edge.route` را می‌بینند؛ جدا از `OPERATOR_SERVICES` |
| `EDGE_IMAGE`, `EDGE_ACME_EMAIL` | **فقط مقدارِ اولیهٔ** صفحهٔ «سرورهای لبه»: imageِ `edgenode` با digest و ایمیلِ Let's Encrypt |
| `DOMAIN_SALT` | کلیدِ ساختِ slug؛ پیش‌فرض از `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)` مشتق می‌شود. **عوض نشود** |

### سرورهای لبه — `0035`، `internal/edges`

فهرستِ لبه‌ها و دو تنظیمِ دامنه (دامنهٔ پایه، روشن/خاموش) در خودِ creator است و از صفحهٔ
«سرورهای لبه»ی پنل عوض می‌شود؛ `BOTS_DOMAIN`، `EDGE_IMAGE` و `EDGE_ACME_EMAIL` فقط بارِ اول
خوانده می‌شوند. subjectها: `admin.edges`, `admin.edge.*` (فقط `OPERATOR_SERVICES`)، `edge.nodes`
و `edge.report` (فقط `EDGE_SERVICES`)، و رویدادِ `evt.v1.creator.edges`.

- لبه بعد از ۴۵ ثانیه بی‌خبری «جواب نمی‌دهد» است (۹۰ ثانیه مهلتِ اولین اتصال).
- حذفِ لبهٔ وصل‌شده اول «تخلیه» می‌خواهد، یا تأییدِ صریح.
- عوض‌کردن یا خاموش‌کردنِ دامنهٔ پایه وقتی ربات آدرس دارد تأیید می‌خواهد. ربات‌ها یکی‌یکی
  (backfill) به دامنهٔ تازه می‌روند و لینک‌هایی که مشتری‌ها قبلاً گرفته‌اند با دامنهٔ قبلی است.

## ارتقای نسخه — `0017`، `internal/rollout`، `agentmanager/UPGRADE.md`

دو ستون که قبلاً یکی گفته می‌شدند حالا جدا هستند:

| ستون | یعنی |
|---|---|
| `subscriptions.version_id` | نسخه‌ای که مشتری **مستحق** است. تمدید می‌برد‌ش. |
| `instances.version_id` | نسخه‌ای که **اجراست**. فقط موفقیتِ یک upgrade عوضش می‌کند (`store.FinishItem`)، هیچ‌چیز دیگری (نه تمدید، نه ضربان، نه reconciler). |

**تمدید** (`store.Renew`) **نسخه را عوض نمی‌کند** (`0018`، قاعدهٔ R3 در `agentmanager/UPGRADE-CHOICE.md`): فقط مدت را
تمدید می‌کند؛ نه `instances.version_id` را دست می‌زند، نه `subscriptions.version_id` را، و هیچ rolloutی نمی‌سازد
(نوعِ `renewal` فقط برای ردیف‌های قدیمی مانده). نسخه مالِ مشتری است: او از `instance.versions` می‌بیند و با
`instance.version.set` عوضش می‌کند؛ پلتفرم فقط نسخهٔ **امنیتی** را به همه می‌رساند.

**جدول‌ها:** `rollouts` (یک fleetِ باز به‌ازای محصول؛ single/customer/rollback آزادند؛ fleet فقط برای نسخهٔ `security`)، `rollout_items`
(حداکثر یک `upgrading` به‌ازای instance)، `version_migrations` (job به‌ازای نسخه و سرور)، `upgrade_notices`.
`products.migrates` و `product_versions.rollback_floor_version_id` تنظیمِ اپراتورند (SQL).
`product_versions.security/notes/released_at` و `products.security_floor_version_id` در `0018`؛ `version_notices` (اعلانِ «نسخهٔ تازه»، یک بار برای هر کاربر و نسخه).

**نسخه‌ی انتخابیِ مشتری** (`0018`، `internal/versionpolicy`، `store/versionchoice.go`): دو subject مشتری —
`instance.versions` (فهرستِ نسخه‌ها با `installable` و دلیل) و `instance.version.set` (کلیدِ idempotency؛ یک rolloutِ `customer` با یک آیتم،
همان runner). تصمیم در یک تابع است (`versionpolicy.Installable`): `same_version`، `instance_not_running`، `change_in_progress`،
`daily_limit`، `below_security_floor`، `below_schema_floor` (بیشینهٔ `rollback_floor` نسخه‌هایی که migrationشان **روی سرورِ همین ربات**
موفق شده)، `not_prepared_on_server` (image روی سرور و، برای محصولِ `migrates`، migration انجام‌شده؛ هیچ migrate jobی از درخواستِ مشتری شروع نمی‌شود).
انتشارِ نسخهٔ `security` کفِ امنیتی محصول را (trigger، فقط به‌جلو) به آن می‌برد؛ **بعدش اپراتور خودش** rolloutِ fleet را می‌زند
(فقط instanceهای پایین‌تر از آن نسخه). ترتیبِ نسخه‌ها همچنان `(created_at, id)` است.

**runner** (`internal/rollout`، هر `ROLLOUT_EVERY`، چند replica امن؛ همهٔ حالت در Postgres):

1. *resolve* — برای هر آیتمِ `upgrading` گزارشِ ضربان (`instances.upgrade_*`، با ساعتِ agent) را می‌خواند:
   `done+succeeded` ← آیتم `done` و `instances.version_id=to`؛ `rolled_back`/`failed` ← آیتم و (fleet) **pause با علتِ failure**؛
   بی‌گزارش ← بعد از ۳۰s همان فرمان با **همان کلید** (`up:<item>`)، بعد از ۱۰ دقیقه `status` مستقیم و `failed`.
2. *migrate* — jobهای `version_migrations` را می‌فرستد (ابتدا `running` در DB، بعد ارسال؛ کلیدِ `mig:<version>:<server>:<attempt>`).
3. *advance* — آیتمِ `pending` اهل است اگر: instance `running` باشد (suspended همیشه رد)، grace فقط با `include_grace`،
   سرور ضربانِ تازه داشته باشد، image روی سرور باشد، و (محصولِ `migrates`) migration موفق شده باشد. اهل‌ها **اول در یک تراکنش claim**
   می‌شوند (`upgrading` + کلید)، **بعد** فرمان می‌رود؛ crash بینِ این دو با ارسالِ دوبارهٔ همان کلید ترمیم می‌شود.
4. *finish* — rolloutی که pending/upgrading ندارد `completed` (یا با آیتمِ failed/rolled_back، `stopped`) می‌شود.

**ترتیبِ نسخه‌ها** `created_at` است؛ rolloutِ نسخه‌ای که **قدیمی‌تر ثبت شده** (backport بعد از ۱.۴) باید `from_version`
صریح بدهد، و پایین‌آوردن نیازمندِ `allow_downgrade` است. `rollback_floor`: بعد از اینکه migrationِ نسخه‌ای با floor روی حتی یک سرور
موفق شد، هدفِ قدیمی‌تر از floor با `rollback_floor` رد می‌شود.

**دروازهٔ انتشار** (trigger در `0017` + `store.ErrNotPrepared`): نسخه‌ای از محصولِ `migrates` نه `released` می‌شود و نه به پلن وصل،
تا migrationش روی **هر** سروری که آن محصول را میزبانی می‌کند موفق شده باشد (یا instanceی همان نسخه را همان‌جا اجرا کند).
اول `admin.version.prepare`.

### جریانِ اپراتور

1. build و `docker load` روی **همهٔ** سرورهای دارای instance؛ digest به `ALLOWED_IMAGES` هر agent (SIGHUP یا restart).
2. نسخه در `product_versions` ثبت (`released=false`)؛ برای محصولِ دارای دیتابیسِ مشترک `products.migrates=true`، و برای نسخه‌ای که
   ستون حذف می‌کند `rollback_floor_version_id`.
3. `admin.version.prepare` ← job روی سرورها؛ `admin.versions` می‌گوید image و migration کجا حاضر است (`VersionServer`).
4. `released=true` و وصلِ پلن (دروازه تا قبلش جلو را می‌گیرد).
5. `admin.rollout.start` (batch=۱ برای نسخهٔ پرریسک). اولین آیتمِ ناموفق کلِ rollout را pause می‌کند؛ اپراتور `admin.rollout` را می‌بیند،
   `resume` یا `abort` می‌کند. تک‌ربات: `admin.instance.upgrade` (همین راهِ تلاشِ دوباره)، و `admin.instance.rollback` به نسخهٔ قبلی.
6. مشتری بعد از `done` (نه rollback و نه شکست) یک بار پیام می‌گیرد (`internal/notify/upgrades.go`، claim قبل از ارسال).

reconciler (`fleet.Reconcile`) فقط اشتراکِ تمام‌شده را پایین می‌آورد و با upgrade نمی‌جنگد؛ اگر وسطِ upgrade اشتراک تمام شود teardown
برنده است و آیتم `skipped(instance_removed)` می‌شود. **انحرافاتِ آگاهانه از ADR:** `abort` بلافاصله `aborted` است (با زمانِ abort؛
آیتم‌های `upgrading` تا پایان می‌روند، چون schema حالتِ پایانیِ بدونِ زمان را نمی‌پذیرد)؛ ستون‌های افزوده‌شده `rollout_items.last_sent_at`،
`version_migrations.attempt/last_sent_at`.

## دامنه‌ها — `edge/DESIGN.md`

**سقفِ دامنه به‌ازای پلن:** `plans.max_domains` (در کاتالوگ هم به‌صورتِ `max_domains` دیده
می‌شود؛ عددِ مؤثر: مقدارِ پلن، وگرنه `DOMAINS_PER_INSTANCE`). `domain.add` سقفِ پلنِ
**فعلیِ** instance (پلنِ subscriptionش) را اعمال می‌کند. `0` = این پلن دامنهٔ اختصاصی
ندارد → `failed_precondition` با دلیلِ `plan_no_domains` (جدا از `domain_limit`). پایین‌آوردنِ
سقفِ یک پلن دامنه‌های موجود را حذف نمی‌کند (grandfathered)؛ فقط افزودنِ جدید را می‌بندد.
`domains` فیلدهای `limit` و `used` (دامنه‌های مشتریِ غیرحذف‌شده) را پر می‌کند.

**رباتهایی که پیش از روشن‌شدنِ `BOTS_DOMAIN` ساخته شده‌اند** (`Service.Backfill`): حلقهٔ هر دقیقه‌ای
به **یکی** از آن‌ها زیردامنهٔ پیش‌فرض می‌دهد (slug از خریدی که آن را ساخته)، canonical می‌کند و
`reconfigure` می‌فرستد؛ یعنی در هر دقیقه حداکثر یک container دوباره ساخته می‌شود. دامنهٔ انتخابیِ
مالک دست نمی‌خورد و اجرای دوباره بی‌اثر است. `public_upstream` از ضربانِ agent یاد گرفته می‌شود؛ تا
آن موقع reconfigure منتظر می‌ماند.

هر ربات یک **زیردامنهٔ پیش‌فرض** دارد، `<slug>.<BOTS_DOMAIN>`، و مشتری می‌تواند تا
`DOMAINS_PER_INSTANCE` دامنهٔ خودش را اضافه کند. جدولِ `instance_domains`
(`internal/domains` منطق، `internal/store/domains.go` ذخیره):

```
pending ──TXT──▶ verified ──CNAME/A──▶ active ──DNS دیگر نه──▶ dangling ──مهلت──▶ removed
   └────────── هر دو با هم ──────────────▲  ▲────── درست شد ───────┘
```

- **slug** ۱۰ نویسهٔ base32 است که با `HMAC-SHA256(DOMAIN_SALT, purchase id)` ساخته می‌شود،
  نه تصادفی: درخواستِ provision `PublicURL` را می‌برد و saga ازسرگرفته‌شده باید همان
  درخواستِ بایت‌به‌بایت را بفرستد (همان قاعدهٔ کلیدهای ولت). سطرِ دامنه در همان
  تراکنشِ completion نوشته می‌شود (`store.CompleteWith`).
- **تأیید:** TXT در `_platform-verify.<host>` باید توکنِ `pv1-…` را داشته باشد (مالکیت)،
  و CNAME باید برابر `EDGE_TARGET` باشد یا A/AAAA زیرمجموعهٔ `EDGE_IPS` (برای ریشه).
  CNAME بدونِ TXT هیچ‌چیز را فعال نمی‌کند. هر resolver جدا پرسیده می‌شود؛ اگر
  resolverهای در دسترس هم‌نظر نباشند یا هیچ‌کدام جواب ندهد، نتیجه **بی‌حکم** است و
  هیچ دامنه‌ای نه بالا می‌رود نه پایین (`resolvers_disagree` / `dns_unreachable`).
- **`failure`** به شکلِ `<کد>: <جزئیات>` است (`txt_missing`، `not_pointing_here`،
  `cloudflare_proxied` (ابرِ نارنجی روشن است و CNAME دیده نمی‌شود)، `resolvers_disagree`، `dns_unreachable`، `never_verified`، `dangling_expired`،
  `instance_removed`)؛ فارسی‌کردنش کارِ کنسول است.
- **آدرسِ اصلی را مالک انتخاب می‌کند، نه سیستم:** دامنهٔ تازه یا تازه‌فعال‌شده
  **هیچ‌وقت** خودکار canonical نمی‌شود (لینک‌های ربات عوض نمی‌شود). مالک با `domain.main`
  یکی از hostهای instance را برمی‌گزیند: زیربدامنهٔ پیش‌فرض (= برگشت به آدرسِ پیش‌فرض) یا
  دامنهٔ مشتریِ `active`. دامنهٔ `pending/verified/dangling` → `failed_precondition` با
  دلیلِ `not_active`؛ hostِ ناشناس یا مالِ دیگری → `not_found`. انتخاب در ستونِ `preferred`
  ذخیره می‌شود (حداکثر یکی؛ instanceی که چیزی انتخاب نکرده، پیش‌فرضش `preferred` است).
- **canonical:** hostِ `preferred` تا وقتی `active` است، وگرنه پیش‌فرض. اگر دامنهٔ
  انتخابی dangling شود canonical به پیش‌فرض برمی‌گردد (یک reconfigure)، چون لینکی که
  روی دامنه‌ای بسازیم که دیگر به ما نمی‌رسد شکسته است؛ ترجیح پاک نمی‌شود، و وقتی DNS درست
  شد و دوباره `active` شد، خودکار canonical برمی‌گردد (یک reconfigure). حذفِ دامنهٔ
  انتخابی ترجیح را پاک می‌کند و پیش‌فرض دوباره `preferred` و canonical می‌شود. انتخابِ
  hostی که همین الان canonical است هیچ reconfigureی ندارد. تغییرِ canonical در همان تراکنش
  `instances.reconfigure_seq` را یکی بالا می‌برد؛ حلقه `reconfigure` را با کلیدِ
  `domain:<instance>:<host>:<seq>` می‌فرستد و فقط بعد از پذیرشِ agent
  `reconfigure_acked` را جلو می‌برد. یعنی crash چیزی را گم نمی‌کند و هر تغییر دقیقاً
  یک restartِ container است.
- **مسیر و گواهی (فقط `EDGE_SERVICES`):** `edge.allow` فقط برای زیردامنهٔ پیش‌فرضِ
  instanceِ زنده و دامنهٔ `active` که DNSاش در `DOMAIN_RECHECK` اخیر تأیید شده
  (قدیمی‌تر → همان لحظه دوباره سنجیده می‌شود) `true` است. `edge.route` برای
  پیش‌فرض و `active` و `dangling` جواب می‌دهد (لینک‌های قدیمی تا حذف کار می‌کنند)،
  نه `pending/verified`؛ و نه برای instanceِ حذف‌شده یا منقضی‌شده یا بدونِ `PublicUpstream`.
- **حذف:** دامنهٔ پیش‌فرض حذف‌شدنی نیست. host در `instance_domains` فقط در میانِ سطرهای
  غیر `removed` یکتاست (partial unique index)، پس سطرِ حذف‌شده برای تاریخچه می‌ماند و
  همان host را بعداً هر کسی می‌تواند دوباره اضافه کند. با حذفِ instance دامنه‌های
  مشتری‌اش هم آزاد می‌شوند.

| subject | کیست | چه می‌کند |
|---|---|---|
| `domain.add`, `domain.verify`, `domain.remove`, `domain.main`, `domains` | hub (مالکِ instance) | افزودن (با توکن)، سنجشِ فوری، حذف، انتخابِ آدرسِ اصلی، فهرست (با `limit`/`used`) |
| `edge.allow`, `edge.route` | فقط `EDGE_SERVICES` | «گواهی مجاز است؟» و «این host به کجا می‌رود؟» |

## وضعیت

بازبینیِ کامل و فهرستِ حفره‌ها به ترتیبِ اهمیت: `REVIEW.md`.

| قطعه | وضعیت |
|---|---|
| `catalog`، `subscription`، `instance`، `placement`، `purchase` | ✅ تست‌شده |
| `migrations` ۰۰۰۱–۰۰۱۷ + ثابت‌ها | ✅ روی Postgres ۱۶ اجرا شد |
| `rollout` — ارتقای نسخهٔ instanceهای زنده (بسته ۲ از ADR-002) | ✅ تست‌شده روی Postgres ۱۶ با agentِ ساختگی؛ با agentd و Dockerِ واقعی هنوز نه (بسته ۵) |
| `domains` — دامنه‌های مشتری، DNS، canonical، `edge.*` | ✅ تست‌شده روی Postgres ۱۶ با DNS و agentِ ساختگی |
| `store` با pgx (guarded update، تراکنشِ completion، تنظیماتِ مهروموم، top-up) | ✅ تست‌شده روی Postgres ۱۶ |
| `payclient` — ولت روی NATS (+ `Transfer`) | ✅ تست‌شده روی nats-server واقعی |
| `saga` — runner، sweeper، پلنِ رایگان، تمدید | ✅ تست‌شده روی Postgres ۱۶ |
| `agentclient` — `agent/v1` روی NATS (+ `reconfigure`) | ✅ تست‌شده روی nats-server واقعی |
| `fleet` — ضربان و reconciler | ✅ تست‌شده روی Postgres ۱۶ |
| `api` + `auth` — `svc.v1.creator.*` | ✅ تست‌شده روی Postgres ۱۶ با ولت و agentِ ساختگی |
| `cmd/creatord` | ✅ build می‌شود؛ روی broker واقعی هنوز اجرا نشده |
| خودِ agentmanager (سمتِ سرور) | ✅ `cmd/agentd` — تست‌شده روی nats-server و Dockerِ واقعی؛ `../agentmanager` |
| `cmd/creatorbot` (رباتِ تلگرامیِ خرید و مدیریت) | ✅ build و تست با Bot API جعلی؛ روی تلگرام و broker واقعی هنوز اجرا نشده. (مالک تصمیم گرفت کنسولِ وب جایگزینِ ربات نیست؛ هر دو کنار هم می‌مانند.) |

## ساخت image

از ریشهٔ مخزن (نه از پوشهٔ سرویس؛ ماژول به `platform-contracts` و `platform-sdk-go` کنارش وابسته است):

```sh
docker build -f creator/Dockerfile --build-arg VERSION=<version> -t registry/creatord:<version> .
```

متغیرهای محیطی در سرِ `creator/Dockerfile` فهرست شده‌اند. migrationها داخل image نیستند؛ اپراتور با `psql` اجرا می‌کند.


## یک ربات تلگرام، یک instance زنده — `0013`

قبلاً هیچ‌چیز جلوی دو instance با یک ربات (یک توکن) را نمی‌گرفت: هر دو روی یک توکن poll می‌کردند،
یکدیگر را خراب می‌کردند و مشتریِ دوم پول داده بود. حالا هویتِ ربات همان `username` است
(بدون `@`، حساس‌نبه حروف):

- دو ایندکس یکتای جزئی: `instances_one_live_per_bot` (instanceهای `desired <> 'removed'`؛ stopped هم نگه می‌دارد چون برمی‌گردد)
  و `purchases_one_in_flight_per_bot` (خریدِ تازه در `requested/held/provisioning`). تمدید خارج از ایندکس است.
- `Begin` برای خریدِ تازه با `username` در یک تراکنش و با advisory lock روی نام چک می‌کند و **قبل از هر hold** با
  `failed_precondition / bot_already_active` (`creatorv1.ReasonBotAlreadyActive`) رد می‌کند؛ ایندکس‌ها پشتوانهٔ race هستند.
  دو خریدار هم‌زمان: دقیقاً یکی می‌برد (تست با ۱۲ goroutine).
- منقضی‌شدن (`Want removed`)، خریدِ `refused`/`failed` و بازپرداخت‌شده نام را آزاد می‌کنند؛ ریتری روی همان ربات بلامانع است.
- `username` خالی (محصول بدون هویتِ ربات، یا فراخوانِ مستقیم) چک نمی‌شود و ایندکس‌ها آن را نمی‌گیرند.
  روی مسیر ربات و پنل `getMe` همیشه username می‌دهد. daemon نمی‌تواند تأیید کند که username با توکنِ داخل `settings` یکی است
  (توکن را نمی‌خواند)؛ این اعتماد به فراخوان است.
- ردیف‌های موجود که قانون را می‌شکنند حذف یا تغییر نمی‌شوند: در هر گروهِ هم‌نام قدیمی‌ترین در ایندکس می‌ماند و بقیه
  `name_check_exempt = true` می‌گیرند (فقط از ایندکس خارج می‌شوند) و migration برای هرکدام `WARNING` می‌نویسد تا اپراتور دستی (stop/remove) حلشان کند.

## اعلانِ پایان مدت — `0014`، `internal/notify`

creatord پیش از قطع‌شدنِ ربات برای مشتری پیام می‌فرستد؛ **فقط ارسال**، با توکنِ creatorbot (`CREATOR_BOT_TOKEN`)، بدون poll،
بدون subject تازهٔ NATS و بدون subscription در ربات (الگوی `ads/internal/notify`).

| env | |
|---|---|
| `CREATOR_BOT_TOKEN` | خالی = اعلان خاموش (یک خط info) |
| `TOPUP_NOTICE_BOT_TOKEN` | اختیاری: توکنِ walletbot برای اعلانِ شارژ (فقط ارسال، بدون poll)؛ خالی = اعلانِ شارژ با `CREATOR_BOT_TOKEN` می‌رود (یک خط لاگ). اعلانِ پایان مدت همیشه با creatorbot |
| `EXPIRY_NOTICE_INTERVAL` | پیش‌فرض `1h`؛ `0` = خاموش |
| `CREATOR_BOT_USERNAME` | برای دکمهٔ `t.me/<bot>?start=bot_<id>`؛ خالی = بدون دکمه |
| `AUTO_RENEWAL_ENABLED` | پیش‌فرض `false`. **تا وقتی runnerِ تمدیدِ خودکار وجود ندارد (`REVIEW.md ۳.۱`) اعلان هرگز وعدهٔ تمدیدِ خودکار نمی‌دهد**؛ وقتی runner ساخته شد این را `true` کنید |

نقطه‌ها: ۷، ۳ و ۱ روز مانده، ورود به grace (با تاریخ توقف) و یک‌بار پس از توقف. هرکدام **یک‌بار برای هر instance، هر `expires_at`، هر نقطه**:
ردیفِ `instance_notices(instance_id, kind, expires_at)` پیش از ارسال با `insert ... on conflict do nothing` claim می‌شود
(چند replica و restart امن)، تمدید `expires_at` را عوض می‌کند پس دورهٔ بعد اعلان‌های خودش را دارد.
بعد از downtime فقط نزدیک‌ترین نقطه می‌رود (هرگز «۷ روز» برای چیزی که فردا تمام می‌شود)؛ نقطه‌ای که از طول پلن بیشتر باشد
رد می‌شود (پلنِ ۳ روزه اعلانِ ۷ روز ندارد). خطای موقت (شبکه، ۴۲۹، ۵xx) claim را آزاد می‌کند و sweep بعد دوباره می‌فرستد؛ خطای دائم
(۴۰۳ بلاک، ۴۰۰ chat not found و سایر ۴xx) claim را `gave_up` نگه می‌دارد، log می‌شود و دیگر تکرار نمی‌شود.
claimِ نیمه‌کاره (مرگِ پراسس) بعد از ۱۵ دقیقه توسط sweeper بعدی گرفته می‌شود، یعنی در نادرترین حالت یک اعلان ممکن است دوبار برود، نه اینکه هیچ‌وقت نرود.
هر پاس حداکثر ۲۰۰ پیام با ۵۰ms فاصله (زیرِ سقف ~۳۰/s). instanceهای رایگان هم مثل پولی با term تمام می‌شوند، پس اعلان می‌گیرند
(متن: تمدید رایگان است). موجودیِ کیف پول برای اعلان‌های پولی خوانده می‌شود و اگر کم باشد مقدارِ کمبود نوشته می‌شود؛ خطای wallet یعنی پیامِ ساده.

## اعلانِ شارژ — `0015`، `internal/notify/topups.go`

وقتی یک top-up **اعتبار می‌گیرد** (واچرِ TON یا تأییدِ اپراتور) یا اپراتور آن را **رد می‌کند**، مشتری پیام می‌گیرد؛ همان مسیرِ ارسالِ
اعلانِ شارژ (فقط ارسال، با `TOPUP_NOTICE_BOT_TOKEN` یعنی توکنِ walletbot؛ بدونِ آن با `CREATOR_BOT_TOKEN`). متن فارسی و escape‌شده با مبلغ و (برای ردّ) توضیحِ اپراتور، و دکمهٔ «باز کردن کیف پول» به walletbot.

- **یک‌بار برای هر تصمیم:** ردیفِ `topup_notices(topup_id, kind)` (`kind` = `approved` | `rejected`) پیش از ارسال با insert claim می‌شود؛ همان قواعدِ `instance_notices` (خطای موقت claim را آزاد می‌کند، خطای دائم `gave_up` می‌ماند، claimِ نیمه‌کاره بعد از ۱۵ دقیقه گرفته می‌شود).
- **ارسال هرگز روی اعتبار اثر ندارد:** sweeper فقط topupهای *تصمیم‌گرفته‌شده* را می‌خواند (جداگانه از `settleTopup`)؛ خطای تلگرام فقط یعنی اعلان نرفت. تصمیم‌های قدیمی‌تر از ۲۴ ساعت خبر نیستند و migration تصمیم‌های پیش از خودش را `gave_up` علامت می‌زند.
- env: `TOPUP_NOTICE_INTERVAL` (پیش‌فرض `15s`، `0` = خاموش)، `WALLET_BOT_USERNAME` (خالی = بدون دکمه)، `TELEGRAM_API_URL` (فقط تست).

## creatorbot (ربات تلگرامیِ مشتری)

مشتری از تلگرام ربات اجاره می‌کند و مدیریتش می‌کند؛ تنظیمات و دامنهٔ هر ربات در وب‌پنل می‌ماند.
بدون state: گفتگو و دکمه‌های تأیید چند دقیقه در Redis می‌مانند، بقیه‌چیز را از creator و ولت می‌پرسد.
کد: `cmd/creatorbot` و `internal/botui`. Dockerfile: `Dockerfile.creatorbot` (build نشده؛ Docker Hub در دسترس نبود).

| متغیر | |
|---|---|
| `BOT_TOKEN`, `NATS_URL`, `REDIS_URL`, `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)` | الزامی؛ نبودنشان استارت را متوقف می‌کند |
| `NATS_NKEY_SEED`/`_FILE`, `NATS_INBOX_PREFIX=_INBOX.creatorbot` | احراز NATS با نقش `creatorbot` |
| `SERVICE_ID` | پیش‌فرض `creatorbot` |
| `PANEL_URL` | آدرس وب‌پنل؛ خالی = دکمه‌های وب‌پنل پنهان |
| `WALLET_BOT_USERNAME` | خالی = دکمهٔ شارژ/کیف پول پنهان |
| `ADS_BOT_USERNAME` | ردیف لینک «📣 تبلیغات» در منوی اصلی؛ خالی = پنهان |
| `AUTO_RENEWAL_ENABLED` | همان مقدار creatord؛ تا `true` نشود صفحهٔ ربات صادقانه می‌گوید تمدید خودکار فعلاً انجام نمی‌شود |
| `HEALTH_ADDR` | پیش‌فرض `:8089` (`/healthz`) |
| `TELEGRAM_API_URL` | فقط برای تست |

جریان‌ها: فروشگاه (`SubjCatalog`)، خرید (پلن، توکن، تأیید، `SubjPurchase`، پیگیری با دکمهٔ بازخوانی)،
ربات‌های من (`SubjInstances`/`SubjInstance`، تمدید `SubjRenew`، `SubjRenewalCancel/Resume`)، خریدها (`SubjPurchases`، صفحه‌بندی)،
موجودی (`wallet.balance` + لینک walletbot). لینک‌های `/start buy_<plan>` و `/start bot_<id بدون inst:>` فقط صفحه را باز می‌کنند.

متن‌ها و دکمه‌ها طبق `rules/22-bot-ux.md`؛ همهٔ صفحه‌ها (و اعلان‌های انقضا/شارژ) در `docs/bot-screens.md` که تست `TestScreensFollowTheGuideAndWriteTheReviewFile` تولید و با راهنما چک می‌کند. دستورها: `/start` `/help` `/cancel`؛ دکمهٔ قدیمی جواب «این دکمه قدیمی است؛ از منو شروع کنید» + منو می‌گیرد.

توکنِ رباتِ اجاره‌ای: پیام کاربر همان لحظه (حتی در خطا) پاک می‌شود؛ با `getMe` اعتبارسنجی می‌شود (username همان‌جا گرفته می‌شود، مثل کنسول)؛
بین پیام و دکمهٔ تأیید فقط به صورت AES-256-GCM (کلید از `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)`، متصل به کاربر و پلن) داخل payload توکنِ تأیید در Redis می‌ماند
با TTL پنج دقیقه و با فشردن دکمه (GETDEL) پاک می‌شود. در لاگ، callback data و state گفتگو هرگز نیست.

## Creatorbot links for the panel

Set `PANEL_AUTH_REDIS_URL` on creatorbot and paneld to the same private
authentication Redis datastore and database. Set `PANEL_URL` to the
panel's HTTPS origin. Paneld's `PUBLIC_URL` must match, and its
`CREATOR_BOT_USERNAME` must name this bot. See
[the panel README](../panel/README.md#panel-password-and-creatorbot-sign-in)
for Redis persistence, access control, and rate limits.

In a private chat, `/panel_login` sends a five-minute, single-use sign-in
link and `/panel_password` sends a separate password setup or change link.
Both commands bind the link to the Telegram sender's numeric ID and show
that ID for future password sign-ins. Users enter panel passwords only in
the panel. Both commands also support Telegram `/start` deep links.

Test issuance, Telegram identity, private-chat enforcement, and throttling
with `PANEL_AUTH_TEST_REDIS_URL` pointing to an isolated local Redis
database and `go test ./internal/botui -run TestPanelAuthenticationLinks -count=1`.

### Platform user administration

Operator-only NATS subjects `svc.v1.creator.admin.users` and
`svc.v1.creator.admin.user` read directory and bot ownership data from
purchases, subscriptions, and top-ups. The panel joins those results with the
wallet balance API.

`svc.v1.creator.admin.user.credit` records the operator, user, reason, TON
minor units, and treasury source in `operator_user_credits` before calling
the existing wallet transfer. The wallet intent is `admin-credit:<key>`
under creator's service identity and appears in statements as `manual_credit`.
The saved source and request key make a retry safe if wallet committed before
creator received the reply. A completed audit row includes `credited_at`.

`svc.v1.creator.admin.user.panel` records grants in
`operator_panel_grants` and resolves only an unexpired grant for the same
operator, session, instance, and current owner. The panel enforces the
operator allowlist and read-only access. Both tables are in
`migrations/0019_admin_users.sql`.

The access checks follow [OWASP authorization guidance](https://cheatsheetseries.owasp.org/cheatsheets/Authorization_Cheat_Sheet.html).
The retry behavior follows the [idempotency pattern for uncertain outcomes](https://stripe.com/blog/idempotency).

## تعویض ربات — `0023`، `internal/tokenswap`

صاحبِ یک ربات می‌تواند توکنِ تلگرامش را عوض کند (ربات جدید، یا همان ربات بعد از revoke) بدونِ از دست دادنِ کاربرها، کدها و فایل‌ها: instance و پوشهٔ دادهٔ آن می‌مانند.

- subjectها: `svc.v1.creator.instance.token` (پرس‌وجو) و `…token.set` (`{user, instance, token, username, key}`)؛ فقط نقشِ `panel` (توکنی که در چتِ تلگرام چسبانده شود در تاریخچهٔ چت می‌ماند؛ پس creatorbot ندارد). مالکیت را creator چک می‌کند (`not_owner`).
- رد می‌شود با `reason` ثابت: `bad_token`، `bot_already_active` (قاعدهٔ «یک ربات، یک instance» مثل خرید؛ ربات فعلیِ خودش مجاز است)، `swap_in_progress`، `swap_limit` (پیش‌فرض ۳ بار در ۲۴ ساعت، `TOKEN_CHANGES_PER_DAY`)، `instance_not_running`، `change_in_progress` (تغییرِ نسخه در جریان؛ و برعکس)، `not_prepared_on_server`، `swap_unavailable`.
- جدول `token_swaps` هم صفِ کار است و هم ممیزی (چه کسی، کدام instance، از کدام ربات به کدام، کی، با چه پایانی)؛ توکن در هیچ ستونِ ممیزی نیست. توکنِ جدید فقط رمزشده (`new_settings_enc`، همان کلیدِ `purchases.settings_enc`) و فقط تا پایانِ تغییر می‌ماند؛ در هر پایانی (done/rolled_back/failed) پاک می‌شود (CHECK در دیتابیس).
- ترتیبِ امن: ۱) ردیف نوشته می‌شود ۲) runner فرمانِ `upgrade` با همان image و `settings` جدید و کلیدِ `ts:<id>` را به agent می‌فرستد ۳) agent با ژورنال/health gate/rollback کار را می‌کند (کانتینرِ قبلی با env دست‌نخورده کنار می‌ماند؛ اگر کانتینرِ جدید سالم نشد، همان برمی‌گردد) ۴) **فقط** با گزارشِ `succeeded` تنظیماتِ خریدِ ذخیره‌شده و `instances.username` در یک تراکنش عوض می‌شوند. کِرَشِ creatord در هر نقطه با ارسالِ دوبارهٔ همان کلید جبران می‌شود؛ سکوتِ agent هرگز «شکست» حساب نمی‌شود (فقط حذفِ instance یا ردِ قطعیِ agent پایان می‌دهد).
- env: `TOKEN_SWAP_EVERY` (۳s؛ ۰ = خاموش)، `TOKEN_CHANGES_PER_DAY`.
