# ads

سرویسِ تبلیغاتِ پلتفرم — **بازنویسیِ ads-bot**، همان‌طور که wallet
بازنویسیِ botpay است. یک پروژه، دو پروسه: سرویسِ `adsd` که پشتِ hub و محصولات است و
رباتِ تلگرامیِ آگهی‌دهنده `adsbot` (`cmd/adsbot`، `internal/botui`) که جدا اجرا می‌شود و فقط با NATS حرف می‌زند. چه چیزی فروخته
می‌شود، روی کدام ربات می‌نشیند، چه کسی از کجا عضو شد و چقدر ماند، به
اجاره‌کننده چقدر پرداخت می‌شود، و از بودجهٔ کدام آگهی‌دهنده.

## آنچه از ads-bot ماند و آنچه عوض شد

ads-bot یک رباتِ telebot بود با «اجارهٔ قفل»: خریدار کانال + بودجه + پاداشِ
هر عضو می‌داد، مالک تأیید می‌کرد، بودجه از botpay کم می‌شد و ربات‌های
رایگان به کمپین وصل می‌شدند. همان جریان اینجاست، با این تفاوت‌ها:

- **بدونِ کتابخانهٔ تلگرام** — `platform-sdk-go/tg` (UP-08)؛ **بدونِ GORM**.
- پول در ولت است، نه در ربات (AD-00): واریز به بودجه = انتقالِ کلیددار
  `user:<id> → system:ads`، و برگشت با کلیدِ `refund:<id>:<budget>`. منفی
  هیچ‌جا راه ندارد (`moneyv1.Positive`، `budget_minor >= 0`، constraintِ
  `spend_within_budget`).
- escrow ۲۴ساعته حذف شد: ماندن پله‌ای پرداخت می‌شود (AD-02)، چیزی برای
  پس‌گرفتن نیست. بودجه سقفِ خرج است؛ تمام شد → `exhausted` و روی هیچ رباتی
  نمی‌نشیند؛ واریز دوباره فعالش می‌کند.
- تأییدِ کمپین فقط در hub است (`/admin/ads/campaigns`)، با
  `svc.v1.ads.campaign.decide`؛ رباتِ تلگرام هیچ کارِ مدیریتی ندارد. آگهی‌دهنده
  در تلگرام خبر می‌گیرد: `adsd` در `Service.OnDecision` فقط پیام می‌فرستد
  (`internal/notify`، بدونِ polling) با `BOT_TOKEN` که همان توکنِ adsbot است.
- «کانال‌های من / ناشر» (سمتِ فروشِ کانال در ads-bot) نیامد: در پلتفرم،
  اجاره‌کنندهٔ ربات جای ناشر است و درآمدش را در hub می‌بیند.

## دو طرف

**سمتِ محصول (`sponsor/v1`).** هر ربات با `svc.v1.sponsor.slots` می‌پرسد چه
دکمه‌هایی نشان بدهد و جوابِ **امضادار** می‌گیرد. جایگاه‌ها دو نوع‌اند: مالِ
پلتفرم (فقط رباتِ رایگان؛ creator تعداد را گفته، اولی اسپانسرِ اصلی) و
اعطاییِ اجاره‌کننده (`OfferedSlots`؛ روی رباتِ پولی همه از این نوع‌اند).
کمپین‌ها به ترتیبِ ثابت و با چرخش بر اساسِ نامِ ربات در جایگاه‌ها می‌نشینند
(`internal/slots`) تا اسپانسرها بین ربات‌ها پخش شوند. هر چکِ عضویت را ربات با
`evt.v1.sponsor.membership` گزارش می‌دهد؛ چتی که روی آن ربات جایگاه ندارد
(قفلِ خودِ اجاره‌کننده) نادیده گرفته می‌شود.

**سمتِ مدیریت (`ads/v1`).** hub برای اپراتور: اسپانسرها (کانالِ خودِ
پلتفرم + قیمتِ هر عضو، و کمپین‌های آگهی‌دهنده‌ها با تأیید/رد/توقف/پایان)،
دسته‌های ربات (نرخ)، قیمت‌گذاری (پله‌های ماندن + کارمزد)، پرداخت‌ها، تسویهٔ
دستی. برای اجاره‌کننده: دستهٔ ربات و درآمدش. برای آگهی‌دهنده
(`/advertise` و رباتِ تلگرام): `campaigns.mine`، `campaign.create`
(کلیددار)، `campaign.fund` (کلیددار)، `campaign.pause`، `campaign.delete`.

## پول

هر عضو = قیمتِ کمپین × نرخِ دستهٔ ربات × سهمِ پله‌ای که به آن رسیده (از یک
دقیقه تا هفت روز؛ پیش‌فرض ۱۰٪، ۲۵٪، ۵۰٪، ۷۵٪، ۱۰۰٪). **دسته را مدیرِ
پلتفرم برای هر ربات می‌گذارد** (AD-03). **رباتِ رایگان کمتر می‌گیرد:**
اجاره‌کننده‌اش `free_share_bps` (پیش‌فرض ۵۰٪، صفحهٔ قیمت‌گذاری) از این مبلغ
را می‌گیرد و بقیه اجارهٔ ربات است که با کارمزد به درآمدِ پلتفرم می‌رود؛
رباتِ پولی همه‌اش را می‌گیرد (AD-01). آگهی‌دهنده همیشه مبلغِ کامل را
می‌پردازد. همه‌چیز عددِ صحیحِ
minor و گِرد به پایین (`internal/settle`؛ تست: مجموعِ پرداخت‌های عمرِ یک
عضو دقیقاً یک قیمت است، نه بیشتر). تسویه روزانه است و **فقط تفاوتِ**
به‌دست‌آمده و پرداخت‌شده را می‌پردازد: ماندنِ طولانی‌تر باز هم پول می‌آورد،
و تسویهٔ تکراری چیزی نمی‌پردازد. ترتیبِ crash-safe: اول سطرِ settlement +
`paid_minor` اعضا در یک تراکنش (یکی به ازای هر ربات در روز، unique)، بعد
انتقالِ کلیددار از `system:ads` به مالک (`settle:<instance>:<day>`) و کارمزد
به `system:revenue` (`…:fee`)، بعد `paid`. پرداختِ نیمه‌کاره در پاسِ بعدی
تمام می‌شود (تست: crash بین ثبت و پرداخت، یک بار پرداخت می‌کند).

ماندنِ اعضای داخل، هر چند ساعت با memberbot (`svc.v1.member.check`) دوباره
چک می‌شود تا کسی که رفته، تا ابد پرداخت نگیرد.

## پولِ آگهی‌دهنده‌ها و سقفِ حساب (G-32)

`system:ads` فقط پولی دارد که آگهی‌دهنده‌ها واقعاً واریز کرده‌اند و **هرگز منفی
نمی‌شود** (wallet: `AllowNegative` ندارد). جریان:

| چه | کجا |
|---|---|
| واریزِ آگهی‌دهنده به بودجه (`campaign.fund`) | `user:<id>` → `system:ads` (escrow؛ کلید `fund:<campaign>:<key>`) |
| پاداشِ اجاره‌کننده (صاحبِ ربات) | `system:ads` → `user:<owner>` (کلید `settle:<instance>:<day>`) |
| کارمزد و سهمِ پلتفرم از رباتِ رایگان | `system:ads` → `system:revenue` (`…:fee`) |
| برگشتِ بودجهٔ خرج‌نشده (حذف/ردِ کمپین) | `system:ads` → `user:<advertiser>` (`refund:<campaign>:<budget>`) |

پس هر خروجی از `system:ads` به بودجهٔ یک کمپین وصل است، و سقفِ بودجه جایی چک
می‌شود که پول شمرده می‌شود: `store.OpenSettlement` ردیفِ کمپین را قفل می‌کند و فقط وقتی
`spent + refunded + مبلغ <= budget` و کمپین `active` است خرج را می‌پذیرد. دو تسویهٔ
هم‌زمان روی یک کمپین نمی‌توانند هر دو از آخرین بودجه بخورند.

اگر بودجه وسطِ کار تمام شود (یا کمپین بین خواندنِ طلب‌ها و نوشتنِ تسویه pause/حذف
شود): `OpenSettlement` با `ErrBudgetExhausted` رد می‌شود، **هیچ‌چیز نوشته نمی‌شود**
(نه تسویه، نه `paid_minor` اعضا، نه خرجِ کمپین‌ها؛ همه در یک تراکنش)، `Settle`
آن ربات را رد می‌کند و ادامه می‌دهد، و پاسِ بعد از نو حساب می‌کند. کمپین با پرداختِ
آخرین ریال `exhausted` می‌شود. هر مرحله idempotent است: ردِ دوباره همان جواب را می‌دهد،
پرداخت‌ها با کلیدِ تسویه replay می‌شوند. اگر انتقالِ wallet رد شود، تسویه `pending`
می‌ماند و پاسِ بعد دوباره امتحان می‌شود.

**کمپین‌های خودِ پلتفرم** (بدونِ آگهی‌دهنده، بدونِ بودجه) سقفشان پولِ دیگری است:
موجودیِ `system:ads` منهای آنچه به آگهی‌دهنده‌ها و تسویه‌های ناتمام بدهکار است
(`Store.Reserved`). اگر پلتفرم خودش به `system:ads` پولی نریخته باشد، این کمپین‌ها
چیزی نمی‌پردازند و چیزی هم «پرداخت‌شده» علامت نمی‌خورد؛ با واریزِ بعدی کل بدهی
در پاسِ بعد پرداخت می‌شود، و هرگز از بودجهٔ آگهی‌دهنده‌ها نمی‌خورد. واریز به
`system:ads` برای این کار عملِ اپراتور است (transfer از خزانه یا هر حسابِ پلتفرم).

حذفِ کمپین اول وضعیت را `deleted` می‌کند (از همان لحظه خرج نمی‌شود) و بعد باقی را
با کلیدِ ثابت برمی‌گرداند؛ تکرارِ حذف بعد از crash همان برگشت را تمام می‌کند.

## اجرا

| متغیر | چیست |
|---|---|
| `POSTGRES_DSN`, `NATS_URL` | لازم؛ `migrations/*.sql` به ترتیب (0001 … 0005) |
| `NATS_NKEY_SEED` | seedِ NKeyِ نقشِ این سرویس (`SU…`)؛ **secret**، هرگز لاگ یا commit نشود. seedِ بدشکل = سرویس بالا نمی‌آید |
| `NATS_NKEY_SEED_FILE` | به‌جای seed: مسیرِ فایلی که seed در آن است (فقط یکی از این دو) |
| `NATS_INBOX_PREFIX` | پیشوندِ پاسخ‌های این نقش، مثلاً `_INBOX.<نقش>`؛ `platform-nats/cmd/natsauth` همراهِ seed می‌نویسد |
| `PLATFORM_PRIVATE_KEY` | همان seedِ hub؛ جوابِ slots با آن امضا می‌شود |
| `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)`, `SERVICE_ID` (`ads`), `OPERATOR_SERVICES` (`panel`) | احراز؛ ads خودش باید در `OPERATOR_SERVICES`ِ creator باشد (instance را از creator می‌پرسد) |
| `ADS_ACCOUNT` (`system:ads`), `REVENUE_ACCOUNT` (`system:revenue`) | مبدأ پرداخت و مقصدِ کارمزد (walletd هر دو را باز می‌کند) |
| `SETTLE_EVERY` (1h), `RECHECK_AFTER` (6h) | حلقه‌ها |
| `BOT_TOKEN`, `ADS_BOT_USERNAME` | اختیاری: فقط **ارسالِ** خبرِ تأیید/ردِ کمپین به آگهی‌دهنده (توکنِ adsbot؛ polling با adsbot است). بدونِ `BOT_TOKEN` خبری فرستاده نمی‌شود. `ADS_BOT_USERNAME` برای لینکِ «ربات را باز کنید» |
| `HEALTH_ADDR` (`:8089`) | `/healthz`, `/readyz` |

## تست

```sh
createdb ads_test && for f in migrations/*.sql; do psql -d ads_test -f $f; done
ADS_TEST_DSN='postgres://…/ads_test' go test ./...
```

### تست با walletd واقعی

```sh
ADS_E2E_PG_ADMIN_DSN='postgres://user:pass@127.0.0.1:5432/postgres?sslmode=disable' \
NATS_SERVER_BIN=/path/to/nats-server \
go test -count=1 -race -v ./internal/e2e/
```

دو دیتابیسِ موقت می‌سازد و بعد حذف می‌کند (کاربر باید `CREATE DATABASE` داشته باشد)؛ بدونِ
`ADS_E2E_PG_ADMIN_DSN` skip می‌شود. اگر `nats-server` ندارید:
`go install github.com/nats-io/nats-server/v2@v2.10.27`.

**واحدِ پول TON است (migration 0005).** payerِ wallet همهٔ قیمت‌ها را به TON می‌گیرد و CREDIT را
اول و برابر خرج می‌کند تا تقسیمِ CREDIT/TON حفظ شود؛ انتقالِ با قیمتِ CREDIT رد می‌شود. پیش‌فرضِ
قدیمیِ `CREDIT` یعنی هیچ کمپینی شارژ و هیچ اجاره‌کننده‌ای پرداخت نمی‌شد (تستِ سرتاسری این را نشان
داد). با TON اعتبارِ آگهی‌دهنده باز هم اول خرج می‌شود (به `system:ads:CREDIT` می‌رود) و CREDIT
غیرقابل‌برداشت می‌ماند، چون wallet تصمیم می‌گیرد پرداخت از کدام دارایی کسر شود.

## اعتماد (AD-07) — fraud-engineِ communitySystem، بدونِ Mongo

`internal/trust` هر ربات را از یک ماهِ اخیرِ `memberships` امتیاز می‌دهد
(۰–۱۰۰) و **می‌گوید چرا**: ماندگاری (۳۵؛ چند نفر تا یک روز نرفتند)،
ماندنِ کوتاه (۲۵؛ رفتن زیرِ ده دقیقه)، هجوم (۲۰؛ بیشترین عضویت در یک
بازهٔ ده‌دقیقه‌ای، فقط با ≥۲۰ عضویت)، حساب‌های مزرعه (۲۰؛ عضوهایی که روی
کلِ پلتفرم ≥۳ ماندنِ کوتاه دارند). زیرِ ۵ عضویت امتیازِ خنثی (۶۰، `few_joins`)
و هرگز نگه داشته نمی‌شود. برچسب‌ها همان communitySystem: `trusted`/`normal`/
`suspicious`/`high_risk`. دلیل‌ها کلیدند (`short_stays`, `mass_join`,
`farm_users`, `low_retention`) و hub ترجمه می‌کند.

یک پیامد دارد: در تسویه، رباتی با امتیازِ زیرِ `hold_below_score` (پیش‌فرض
۴۰، صفحهٔ قیمت‌گذاری) تسویه‌اش **`held`** باز می‌شود — ثبت می‌شود،
`paid_minor` اعضا و خرجِ کمپین‌ها می‌خورد، ولی پولی جابه‌جا نمی‌شود. اپراتور
در تبِ پرداخت‌ها **آزاد** می‌کند (پرداختِ عادی) یا **باطل** (کسی پول
نمی‌گیرد، خرج به بودجهٔ آگهی‌دهنده‌ها برمی‌گردد و کمپینِ exhausted اگر پول
دارد active می‌شود؛ `paid_minor` می‌ماند تا همان ماندن‌ها دوباره درآمد
نسازند). امتیاز روی instance می‌ماند و فقط اپراتور می‌بیندش. جایگاه‌ها هرگز
به‌خاطرِ امتیاز بسته نمی‌شوند: امتیاز ابزارِ آدم است، نه خودکار.

## نسبت با communitySystem

`github.com/mrjvadi/communitySystem` (community-service + fraud-engine) همان
مسئله را از سمتِ «کانال/گروهِ ثبت‌شده» حل می‌کرد. آنچه از آن اینجاست:
پنجرهٔ اعتبارسنجیِ ماندن (پله‌های AD-02)، تأییدِ pending → active توسطِ مدیر
(کمپین‌ها)، سهمِ پلتفرم (کارمزد + اجارهٔ رباتِ رایگان)، idempotency روی
درآمد، و امتیازِ اعتماد با `held` (AD-07، بالا). آنچه نیامده: سهمِ ۴۰٪
اعضای گروه (فقط اگر گروه به کمپین‌ها اضافه شود) و ذخیرهٔ تاریخچهٔ رفتاری در
Mongo (لازم نیست؛ همان `memberships` کافی است).

## ساخت image

از ریشهٔ مخزن (نه از پوشهٔ سرویس؛ ماژول به `platform-contracts` و `platform-sdk-go` کنارش وابسته است):

```sh
docker build -f ads/Dockerfile --build-arg VERSION=<version> -t registry/adsd:<version> .
```

متغیرهای محیطی در سرِ `ads/Dockerfile` فهرست شده‌اند. migrationها داخل image نیستند؛ اپراتور با `psql` اجرا می‌کند.

## adsbot — رباتِ تلگرامیِ آگهی‌دهنده (`cmd/adsbot`, `internal/botui`)

رباتِ بدونِ دیتابیس که فقط با NATS حرف می‌زند: پنج subject آگهی‌دهنده
(`campaigns.mine`, `campaign.create/fund/pause/delete`؛ کانال: پستِ فوروارد‌شده، `@username` یا شناسهٔ عددی؛ برای کانالِ عمومی لینکِ عضویت پیشنهاد می‌شود) و `wallet.balance`؛ نقشِ NATS با نامِ
`adsbot` (`platform-nats/roles.go`) دقیقاً همین‌ها را دارد و چیزی کم نبود. تأییدِ کمپین
(اپراتور) فقط در پنل است. رباتِ قدیمیِ داخلِ `adsd` (`internal/bot`) حذف شد (نسخهٔ پشتیبان: `_retired/ads-internal-bot-2026-11-06.tar.gz`)؛
`adsd` فقط پیامِ تصمیم می‌فرستد.

| متغیر | چیست |
|---|---|
| `BOT_TOKEN`, `REDIS_URL`, `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)` | لازم؛ نبودنِ هرکدام = بالا نمی‌آید |
| `NATS_URL`, `NATS_NKEY_SEED`/`_FILE`, `NATS_INBOX_PREFIX=_INBOX.adsbot` | اتصال و نقش |
| `SERVICE_ID` (`adsbot`) | هویتِ سرویس؛ کلید امضای جدا (LAW-SECCLOSE-01) |
| `ADS_ASSET` (`TON`) | واحدِ قیمت؛ ربات نمی‌تواند از ads بپرسد (`settings` فقط اپراتور) |
| `WALLET_BOT_USERNAME`, `ADS_BOT_USERNAME`, `CREATOR_BOT_USERNAME` | لینکِ عمیق؛ خالی = دکمه نمی‌آید |
| `HEALTH_ADDR` (`:8091`) | `/healthz` (NATS و Redis) |

جریان‌ها (همه با ویرایشِ همان پیام): **کمپین‌های من** (فهرستِ صفحه‌بندی‌شده و صفحهٔ جزئیاتِ
هر وضعیت)، **کمپین جدید** (پستِ فوروارد‌شده یا شناسهٔ عددی ← عنوان ← لینک ← قیمت ← تأیید؛
می‌گوید به اپراتور می‌رود و چیزی کم نمی‌شود)، **شارژ** (مبلغ ← تأیید با بودجه و موجودیِ قبل و بعد؛
موجودیِ ناکافی = لینکِ `topup` رباتِ کیف پول)، **توقف/ادامه**، **حذف** (مبلغِ برگشتی و
آنچه خرج‌شده/در حال تسویه برنمی‌گردد را می‌گوید)، **موجودی**. هر کارِ پولی یا برگشت‌ناپذیر:
ورودی ← صفحهٔ تأیید ← توکنِ یک‌بارمصرفِ `botkit` ← فرمان با `Redemption.Key`؛ در timeout
توکن برمی‌گردد و همان کلید دوباره می‌رود. توقف/ادامه کلید ندارد، پس قبل از ارسال وضعیت دوباره
خوانده می‌شود و اگر عوض شده باشد کاری نمی‌کند.

ظاهر و متن‌ها طبقِ `rules/22-bot-ux.md`: آیکنِ مشترک و یک دکمهٔ رنگی در هر صفحه، شمارندهٔ مرحله در ویزاردِ «کمپین جدید»
(مرحلهٔ ۲ از ۴)، «خرج‌شده: ۱٫۲ از ۵ TON» و نوارِ پیشرفتِ متنی در صفحهٔ کمپین، رقمِ فارسی، `/start` با deep link
(`c<id>` صفحهٔ کمپین، `f<id>` شارژ، `new` کمپین جدید؛ اعلانِ `adsd` با همین‌ها یک دکمه می‌دهد)، منوی دستورها
(`SetCommands`) و دکمهٔ قدیمی که همیشه جواب می‌دهد. همهٔ صفحه‌ها در `docs/bot-screens.md` هستند؛ فایل را
`TestScreensDoc` دوباره می‌نویسد (و قواعدِ راهنما را روی هر صفحه چک می‌کند).

ساخت: `docker build -f ads/Dockerfile.adsbot -t registry/adsbot:<v> .` (از ریشه). تست:
`go test -race ./internal/botui ./cmd/adsbot` (Bot APIِ جعلی + ads/walletِ جعلی؛ Redis لازم نیست).

## کمپین بازدید و قیمت هر ۱۰۰ (۱۸ دسامبر ۲۰۲۶)

کمپین دو نوع است: `join` (عضویت، با پله‌های ماندن) و `view` (یک تبلیغ/بنر که به هر
کاربر فقط یک بار نشان داده می‌شود). قیمت هر دو **هر ۱۰۰ واحد** و فقط **TON** است؛
برای n واحد: `floor(n × price_per_100 / 100)` (گِرد به پایین، یک بار روی کل شمارش).
قراردادِ محصول: `sponsor/v1` (`Slot.Kind="view"`، `SubjView`/`ViewEvent`). بازدیدِ
`(campaign, user)` در کل پلتفرم یکتاست و اولین ربات می‌برد؛ سقف‌های هر ربات
(۲۰ بازدید/کاربر/روز، ۱۲۰/دقیقه) بازدیدِ اضافه را `flagged` می‌کنند: پرداخت نمی‌شود و
به امتیاز اعتماد (`view_flood`) می‌رود. عکسِ تبلیغ در adsd ذخیره می‌شود (JPEG
بازکدگذاری‌شده، شناسه = sha256) و پنل با `svc.v1.ads.creative.get` برای
`/m/ads/<sha>.jpg` می‌گیرد. `PUBLIC_URL` آدرسِ پنل برای ساختنِ `photo_url` است.

## لینک واحد کمپین و intent کلیک (مهاجرت ۰۰۱۲، LAW-ADS-LINK-01)

- هر کمپین عضویت **یک لینک خصوصی درخواست‌عضویت** برای همه ربات‌ها دارد
  (`campaign_shared_links`): سیستم آن را با نام `ads:<campaign>` و
  `creates_join_request` پیشاپیش می‌سازد، یا تبلیغ‌دهنده لینک خودش را
  می‌دهد (`campaign.create` با `join_url` یا `svc.v1.ads.campaign.link`؛
  خالی یعنی سیستم بسازد). لینک تبلیغ‌دهنده تا وقتی یک درخواست عضویت
  واقعی از همان لینک در همان چت آن را ثابت نکند (`awaiting_test`) به هیچ
  رباتی نشان داده نمی‌شود؛ آن درخواست اثبات هم پولی نمی‌سازد و pending
  می‌ماند. لینک عمومی `@username` رد می‌شود. لینک سیستمی که تلگرام
  درخواست‌عضویت نساخته باشد همان لحظه revoke و هرگز نشان داده نمی‌شود؛
  لینک تبلیغ‌دهنده را پلتفرم هرگز revoke نمی‌کند.
- دکمه اسلات shared یک callback است، نه URL: کلیک صریح کاربر در ربات
  مبدأ با `evt.v1.sponsor.join.intent` ثبت می‌شود (کمپین، چت، instance،
  کاربر، nonce؛ 10 دقیقه؛ امضای ads روی رکورد) و فقط بعد از آن لینک نشان
  داده می‌شود. کلیک رباتی که کمپین را نشان نمی‌دهد، کلیک کاربر دیگر،
  intent منقضی یا جعلی هیچ انتسابی نمی‌سازد.
- ربات ممبر پیش از approve از `svc.v1.member.join.decide` می‌پرسد: آخرین
  intent معتبر مصرف می‌شود، عضویت همان‌جا یک بار به حساب ربات مبدأ شمرده
  و درخواست approve می‌شود. بدون intent معتبر درخواست pending می‌ماند و
  پولی ندارد، هر که بعداً approve کند. عضو تکراری decline می‌شود و دوباره
  شمرده نمی‌شود. تصمیم ثبت می‌شود و retry همان جواب را می‌گیرد.
- کمپین‌های قدیمی (`legacy_url`) تا فعال شدن لینک واحد، لینک قبلی را نشان
  می‌دهند و در همان بازه (و تا `SlotsTTL + 10m` بعد از فعال شدن) گزارش
  محصول هم عضو می‌سازد. لینک‌های per-bot قبلی (`campaign_links`) دیگر
  ساخته نمی‌شوند؛ گزارش دیرهنگام از آن‌ها هنوز شمرده و لینک افتاده‌شان
  revoke می‌شود.
- وقتی هیچ ربات ممبری کانال را پوشش ندهد یک قطعی (`coverage_gaps`) باز
  می‌شود: آمار و پول تا `valid_until` و درخواست عضویت در قطعی pending و
  بدون مصرف intent. با برگشت ربات، `coverage_rechecks` عضوها را دوباره
  بررسی می‌کند. `membership_stays` هر ورود و خروج را جدا نگه می‌دارد و
  پاک نمی‌شود.
- پول واقعی همچنان پشت دروازه احراز per-instance و مدرک واقعی تلگرام
  است: instance روی باس هنوز خوداظهاری است.

## رسیدن حتمی عضویت‌ها و قطعی‌ها

- ربات ممبر هر ورود، خروج و تغییر پوشش را تا تأیید ads در صف ماندگار خودش نگه می‌دارد (`PUBLISHER_STATE_DIR/outbox.jsonl`، سقف ۵۰٬۰۰۰؛ پر شود در لاگ `OUTBOX FULL`).
  ads رویداد ذخیره‌شده یا همیشه‌نامعتبر را «انجام شد» جواب می‌دهد و بقیه را «دوباره بفرست». رویدادهای هر کانال به ترتیب اعمال می‌شوند و زمان، زمان خود رویداد است.
- ربات ممبر برای این کار به inbox نیاز دارد: کانفیگ NATS و `memberbot.env` را با `natsauth` دوباره بسازید (`NATS_INBOX_PREFIX=_INBOX.memberbot`).
- `ADMIN_IDS` (اختیاری، شناسه‌های تلگرام با ویرگول): پیام خروج ربات ممبر از کانال و پر شدن سقف لینک دعوت.

## ترتیب استقرار این نسخه

۱. **کانفیگ NATS**: با `platform-nats/cmd/natsauth` دوباره ساخته شود (نقش memberbot حالا inbox دارد) و `memberbot.env` تازه (`NATS_INBOX_PREFIX=_INBOX.memberbot`) گذاشته شود؛ بازخوانی NATS فقط با `kill -HUP` روی PID.
۲. **ads** (مهاجرت ۰۰۱۰). ۳. **memberbot** (با volume `memberbot-data` و `PUBLISHER_STATE_DIR=/data`). ۴. **creator**. ۵. **panel**.

پیش از استقرار `ADMIN_IDS` (شناسه‌های تلگرام اپراتور) برای adsd تنظیم شود، وگرنه پیام قطعی و سقف لینک به کسی نمی‌رسد.

## Reports by id and campaign limits (0011)

- Every campaign, and every campaign on one bot or publisher chat, has an 8-character id (`report_runs`), made when a list or a
  campaign report is first read. The id is not a key: `svc.v1.ads.report.*` checks who asks. Operator: everything. Advertiser:
  their campaign and its parts. Bot/chat owner: that part. Anyone: a report whose sharing is on. Only an operator gets people.
- Figures are read from the rows money is paid from. Time per person is `counted_stays()` (migration 0010), the same as
  settlement. A figure that cannot be measured (views of a channel post) is listed in `unavailable`, never 0.
- Limits (members, viewers, start, end; all off by default) are applied by database triggers. The first one reached ends the
  campaign once (`ended_at`, `ended_reason`): it is shown no more and nothing new is counted. Its state and budget are not
  changed, so counted members go on being paid; the advertiser gets the rest back by ending the campaign.
- A row takes a place under a cap whenever it becomes counted: a new join, or a void one counted again (re-check after a gap,
  `countAfterAll`, a later join). The member cap is hard: whoever was counted first keeps the place. A join from before a
  time limit still counts when restored later.
- Starting again (`limits.save` on an ended, funded campaign) opens a new run with new ids. The closed run keeps its limits
  in `campaign_periods` and its figures as of the restart. People, viewers and caps of the new run count from its start;
  payment stays per person per chat over the campaign's life. A publisher chat that already has the campaign's post does not
  get it again.
- The end notice is claimed (`ended_claim_at`) and marked (`ended_told`) after it is sent; an unsent one is retried after
  15 minutes.
- Sections hidden by the operator (`settings.report_hidden`) are left out of the answer for everyone else.
- Deploy order: NATS roles (platform-nats), ads (runs 0010 and 0011), adsbot, panel.

## Publisher bot links (adsd environment)

| Name | Meaning |
|---|---|
| `PUBLISHER_CHANNEL_BOT_URL` | optional public URL of the channel publisher bot shown to publishers; empty hides the link |
| `PUBLISHER_GROUP_BOT_URL` | optional public URL of the group publisher bot shown to publishers; empty hides the link |
