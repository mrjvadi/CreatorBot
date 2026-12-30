# ارتقای نسخهٔ instanceهای در حال اجرا (ADR-002)

**وضعیت:** پیشنهادی، منتظر بازبینی مالک · ۲۰۲۶-۱۱-۱۰
**دامنه:** agentmanager (`upgrade`، `job`) · creator (rollout، migration run، اطلاع‌رسانی) ·
محصول‌های دارای دیتابیس مشترک (runner مهاجرت) · panel (صفحهٔ «نسخه‌ها و به‌روزرسانی»)
**وابسته به:** `DESIGN.md` (ADR-001، به‌ویژه §۵ و §۱۴)، `creator/REVIEW.md` §3.9،
`platform-contracts/{agent,creator,product}/v1`، `platform-nats/roles.go`

این سند فقط **طراحی و قرارداد** است؛ کدی که اینجا توصیف می‌شود هنوز نوشته نشده.
قراردادها (و تست‌هایشان) همراه این سند نوشته شده‌اند:

| چه | کجا |
|---|---|
| فرمان‌های `upgrade` و `job`، `InstanceStatus.Upgrade`، `Heartbeat.Jobs` | `platform-contracts/agent/v1/upgrade.go` |
| subjectهای ادمینِ rollout و انواعشان، reasonهای پایدار | `platform-contracts/creator/v1/rollout.go` |
| ورودیِ `migrate` و محیطِ job | `platform-contracts/product/v1/migrate.go` |
| نقش‌های NATS | `platform-nats/roles.go` (`rolloutCreatorSubjects`، `agentCommands`) |

---

## ۰. خلاصه در ۱۵ خط

1. agentd فرمانِ `upgrade` می‌گیرد: **stop-first** (یک توکنِ تلگرام را دو پراسس نمی‌توانند poll کنند)،
   containerِ قدیمی با `rename` به `…-prev` می‌رود و نگه داشته می‌شود، containerِ جدید با همان نامِ
   محلی، همان دیتا و برچسب‌ها و imageِ تازه ساخته می‌شود.
2. دروازهٔ سلامت: `/healthz` باید ۱۵ ثانیهٔ پیاپی ۲۰۰ بدهد، داخل پنجرهٔ ۱۲۰ ثانیه، بدونِ restart.
   موفق → `prev` حذف؛ ناموفق → جدید stop و به `…-failed` (برای لاگ) می‌رود، قدیمی برمی‌گردد و
   `rolled_back` با reason گزارش می‌شود.
3. اتمیک‌بودن با **یک فایلِ journal** (`DATA_ROOT/.upgrade/<نام>.json`، ۰۶۰۰، fsync+rename) و
   بازیابیِ **مبتنی بر واقعیت** (container‌هایی که هستند را می‌خواند، نه فقط فاز را): بعد از هر crash
   یا یک containerِ جدیدِ سالم هست یا قدیمی برگشته؛ هرگز دو تا، هرگز صفر (مگر `failed` که صریح گزارش می‌شود).
4. نتیجه در **پاسخِ فرمان نیست**؛ در heartbeat/status است (`InstanceStatus.Upgrade`) و تا upgradeِ بعدی
   می‌ماند، پس creator با از دست دادنِ یک heartbeat چیزی را گم نمی‌کند (گزارشِ level، نه edge).
5. مهاجرتِ دیتابیسِ مشترک **expand-only** است و با فرمانِ `job` (یک containerِ one-shot از imageِ
   نسخهٔ جدید با آرگومانِ `migrate`) **پیش از اولین upgrade روی هر سرور** اجرا می‌شود. creator خودش
   هرگز DSN مالک را نمی‌بیند؛ آن در `ENV_DIR/<product>.migrate.env` روی خودِ سرور است.
6. creator مالکِ rollout است: جدول‌های `rollouts`، `rollout_items`، `version_migrations`، `upgrade_notices`؛
   حالتِ آیتم‌ها `pending/upgrading/done/rolled_back/failed/skipped`؛ runner بعد از crash از DB ادامه می‌دهد
   و فرمانِ agent با کلیدِ ثابت (`up:<item>`) دوباره‌فرستادنی است.
7. پیش‌فرضِ شکست: **اولین آیتمِ rolled_back/failed کلِ rollout را pause می‌کند**؛ اپراتور resume/abort می‌کند.
8. **باگِ موجود که این طرح را الزامی می‌کند:** `store.Renew` همین الان `instances.version_id` را در تراکنشِ تمدید
   عوض می‌کند، بدونِ هیچ redeploy. یعنی creator «نسخه‌ای که اجراست» را دروغ می‌گوید. بعد از این طرح
   `instances.version_id` فقط با موفقیتِ upgrade عوض می‌شود و تمدید فقط `subscriptions.version_id` (حقِ مشتری)
   را می‌برد و یک آیتمِ `renewal` می‌سازد (§۵.۵).
9. زمانِ قطعیِ هر ربات: معمولاً ۵–۱۰ ثانیه؛ بدترین حالتِ موفق ≈ ۳۰ ثانیه؛ بدترین حالتِ rollback با imageِ
   کاملاً خراب ≈ ۳ دقیقه (§۷). آپدیت‌های تلگرام تا ۲۴ ساعت در صف می‌مانند و گم نمی‌شوند.
10. هیچ‌کس جز `creator` به agent فرمان نمی‌دهد؛ فقط `panel` subjectهای ادمینِ rollout را دارد؛ ربات‌ها هیچ‌کدام را ندارند
    (تست‌های `platform-nats`، از جمله روی nats-server واقعی).
11. تست: unit با runtimeِ ساختگی (crash در هر نقطه)، Dockerِ واقعی، و E2E روی devstack با **imageِ عمداً خراب**
    که باید rollback شود، بعد upgradeِ زندهٔ رباتِ تست (§۱۲، §۱۳).

---

## ۱. چه چیزی خراب بود

- agentd عملیاتِ upgrade ندارد؛ `reconfigure` (§۱۴ ADR-001) با همان imageِ قبلی دوباره می‌سازد.
- `saga.renew` مقدارِ `next.Version` را به نسخهٔ فعلیِ پلن می‌برد (`saga.go:462`) و
  `store.Renew` (`store/console.go:51`) همان لحظه `instances.version_id` را هم عوض می‌کند.
  نتیجه: پنل و `Instance.Version` می‌گویند «۱.۴» ولی containerِ ۱.۳ اجراست. «تمدید ربات را به نسخهٔ X می‌برد»
  امروز یک وعدهٔ دروغ است (REVIEW §3.9).
- اصلاحِ باگ‌ها به رباتِ فروخته‌شده نمی‌رسد، مگر با teardown+خرید دوباره (که داده را می‌برد).
- محصولِ uploader یک دیتابیسِ Postgres مشترکِ چندمستأجره دارد (RLS) و **runnerِ migration ندارد**:
  `devstack/scripts/up.sh` فایل‌ها را با `psql` و جدولِ `_devstack_migrations` اعمال می‌کند. تا نسخهٔ جدید
  schema عوض کند، چیزی نیست که آن را ایمن اجرا کند.

---

## ۲. agentd: فرمانِ `upgrade`

### ۲.۱ چرا stop-first، و هزینه‌اش

یک توکنِ ربات را فقط یک `getUpdates` می‌تواند نگه دارد (Telegram → ۴۰۹ Conflict)؛ blue/green با دو پراسسِ
هم‌زمان برای ربات‌های polling ممکن نیست. پس: stop قدیمی ← start جدید. هزینه چند ثانیه قطعی است (§۷)؛ در
مقابل **آپدیت‌ها از دست نمی‌روند** چون تلگرام تا ۲۴ ساعت نگه می‌دارد و offset با تأییدِ پراسسِ جدید جلو می‌رود.
(محصول‌های webhook-محور بعداً می‌توانند start-first شوند؛ این ADR آن را نمی‌خواهد.)

### ۲.۲ نامگذاری و برچسب‌ها

| container | نام | `platform.role` | شمارش در `used`/حافظه |
|---|---|---|---|
| فعلی | `inst-<h24>` (= `LocalName`) | — | بله |
| قدیمیِ نگه‌داشته | `inst-<h24>-prev` | `previous` | **نه** (stop است) |
| جدیدِ ناموفق (برای لاگ) | `inst-<h24>-failed` | `failed` | **نه** |

- نامِ محلی و DNS و پوشهٔ داده برای instance ثابت می‌ماند؛ پس `admin_url`/`public_upstream` عوض نمی‌شود.
- containerِ جدید برچسب‌های قدیمی را می‌گیرد، با این تغییرها: `platform.artifact_ref`، `platform.version`،
  `platform.upgrade_key=<key>`، `platform.prev_artifact_ref`. `platform.provision_key` **دست‌نخورده**
  (provisionِ تکراریِ saga هنوز duplicate است — همان استدلالِ §۱۴ ADR-001).
- حداکثر یک `-prev` و یک `-failed` برای هر instance؛ شروعِ upgradeِ بعدی و teardown آن‌ها را (فقط اگر
  `managed=true` و برچسبِ `platform.instance` برابر باشد) پاک می‌کند.
- `Tick` containerهایی که `platform.role` دارند را **ریستارت نمی‌کند، شمارش نمی‌کند و warn نمی‌دهد**؛ ولی
  اگر instance سنگِ قبر داشته باشد همهٔ containerهای آن instance (فعلی، prev، failed) را با `startFinish`
  جمع می‌کند (`finish` باید به‌جای نام، با برچسبِ `platform.instance` پیدا کند).
- لایهٔ runtime: متدِ جدیدِ `Runtime.Rename(ctx, id, name)` → `POST /containers/{id}/rename?name=`. proxyِ
  سوکت با `CONTAINERS=1 POST=1` اجازه می‌دهد (همان endpointهای قبلی)؛ تغییری در compose لازم نیست.

### ۲.۳ journal

یک فایل به ازای instance: `DATA_ROOT/.upgrade/<نام محلی>.json` (۰۶۰۰، `writeAtomic` = temp + fsync + rename، همان
تکنیکِ tombstone/`pending.go`). محتوا: همان `agentv1.UpgradeStatus` (key، target، version، previous، phase،
outcome، reason، started_at، at) به‌علاوهٔ میدان‌های داخلی `prev_id`، `prev_local_image`، `target_local_image`،
`prev_was_healthy`، `monitor_seconds`، `deadline` و **specِ کاملِ containerِ جدید** (با env؛ همان مرزِ
اعتمادِ `pending.go`: پوشهٔ دیتا، هرگز لاگ نمی‌شود).

- فایل **همان گزارش** هم هست: `phase=done` یعنی تمام شده و فایل می‌ماند تا upgradeِ بعدی یا teardown؛
  `Tick` آن را در `InstanceStatus.Upgrade` می‌گذارد. بدونِ فایلِ جداگانهٔ «نتیجه».
- هر گذار **اول** در journal نوشته می‌شود، **بعد** اجرا. پس journal همیشه «نیتِ جاری» را می‌گوید، نه تاریخچه.
- فایل در `removeData` (teardown) پاک می‌شود. `Provision` با کلیدِ دیگر روی همان instance همچنان `already_exists`.

### ۲.۴ پذیرش (زیرِ قفلِ instance، همه چیز پیش از اولین تغییر)

به ترتیب، هر رد = خطای `errors/v1` بدونِ هیچ تغییر:

1. auth، `Validate`، `checkInstance` (مثلِ همهٔ فرمان‌ها).
2. سنگِ قبر → `failed_precondition/instance_gone`.
3. journal با **همین key**: `Duplicate:true` با فاز/نتیجهٔ فعلی. journal با key دیگر و `phase≠done`:
   `failed_precondition/upgrade_in_progress`. `reconfiguring[inst]` یا فایلِ `pending`: `reconfigure_in_progress`.
4. container (فعلی) با `managed()` پیدا نشد → `failed_precondition/not_found`.
5. `LabelArtifactRef == target` و journalِ در جریان نیست → `AlreadyCurrent:true`، `Outcome:succeeded`، **هیچ restart**
   (idempotency به‌ازای (instance، imageِ هدف)، حتی با key جدید).
6. `ArtifactRef` در `ALLOWED_IMAGES` نیست → `image_not_allowed`؛ روی ماشین نیست → `image_not_present`.
   (`DRAINING` مانعِ upgrade نیست: ظرفیتِ جدید نمی‌گیرد.)
7. حافظه: بدونِ `memory_mb` یا کمتر/مساوی فعلی → نیازی به admission (stop-first، همان فضا). افزایش → باید
   `free + limitِ فعلی ≥ جدید` باشد، وگرنه `no_memory`.
8. env و specِ جدید **همین‌جا ساخته می‌شود** (نه بعد از stop): `base.env` + `<product>.env` **تازه** از دیسک،
   رویش متغیرهای رزروشدهٔ **instance** از containerِ فعلی (`PRODUCT_INSTANCE_ID`، `OWNER`، `SUBSCRIPTION`،
   `SETTINGS`، `PUBLIC_URL`، `PLATFORM_SLOTS`، `FREE`)، `PRODUCT_VERSION=<version>` و `PRODUCT_PLATFORM_KEY`
   از cfg. چرا تازه؟ نسخهٔ جدید ممکن است متغیرِ زیرساختیِ جدید بخواهد یا seed چرخانده شده باشد؛ بازسازی از
   `Inspect` (مثلِ reconfigure) آن را از دست می‌دهد. خطای خواندنِ env → `internal`، هنوز هیچ تغییری نشده.
9. journal (`phase=stopping`) نوشته می‌شود، **پاسخِ فرمان** `phase=stopping` برمی‌گردد و کار در پس‌زمینه می‌رود.

### ۲.۵ ماشینِ حالت

```
              accept(§۲.۴)
   idle ───────────────────────▶ STOPPING ──stop(old) ok──▶ STARTING ──create+start ok──▶ VERIFYING
    ▲                              │ stop fails                  │ create/start fails          │
    │                              ▼                             ▼                              │ gate ok
    │                       done(rolled_back,         ROLLING_BACK ◀──────gate fails───────────┤
    │                        stop_failed)                 │                                     ▼
    │                       [old never stopped]           │ new stopped+renamed -failed     COMMITTING
    │                                                     │ old renamed back + started          │ remove prev
    │                                                     ▼                                     ▼
    └───────────────────────────────────── done(rolled_back | failed) ◀──────────────────── done(succeeded)
```

گام‌ها (هر کدام «اول journal، بعد عمل»):

**STOPPING** — `Stop(old, 20s)` بدونِ قفل (مثلِ reconfigure: status منتظر نماند). موفق ← زیرِ قفل: سنگِ قبر؟
(teardown برنده؛ فایل پاک می‌شود). وگرنه `Inspect(old)` باید `exited` باشد. `Stop` شکست ← `done(rolled_back, stop_failed)`
و **هیچ‌چیز تغییر نکرده** (old هنوز اجراست یا Tick بازش می‌گرداند).

**STARTING** — زیرِ قفل و با چکِ سنگِ قبر: `Rename(old → -prev)`، `Create(new, name=LocalName)`، `Start(new)`.
اگر `Create/Start` شکست خورد → ROLLING_BACK با `start_failed`. نوشتنِ `phase=verifying` با `verify_from=now` و
`deadline=now+monitor`.

**VERIFYING** — حلقهٔ دروازهٔ سلامت (§۳) در یک goroutine؛ هر ۱ ثانیه. بعد از crashِ agentd توسطِ `Tick` از نو
گرفته می‌شود (§۲.۷). موفق ← COMMITTING؛ شکست ← ROLLING_BACK با reasonِ همان شکست.

**COMMITTING** — `Remove(prev)`؛ سپس `done(succeeded)`. شکستِ remove فقط لاگ است و `Tick` تکرار می‌کند
(خطر ندارد: prev متوقف است و شمرده نمی‌شود).

**ROLLING_BACK** — به این ترتیب و **با این شرط‌ها**:
1. `Stop(new)` و تأییدِ `exited` — **تا این موفق نشده، old شروع نمی‌شود** (هرگز دو تا). خطای موقتِ engine →
   `Tick` با backoffِ restart دوباره امتحان می‌کند.
2. `Rename(new → -failed)` (اگر rename شکست خورد: `Remove(new)`)؛ لاگِ containerِ ناموفق برای اپراتور می‌ماند.
3. `Rename(prev → LocalName)`، `Start(old)`.
4. اگر `prev_was_healthy` بود: ۶۰ ثانیه صبر برای ۲۰۰؛ سالم نشد ← `done(failed, rollback_unhealthy)`. اگر old قبل از
   upgrade هم سالم نبود (مثلاً crash-loop — upgrade همان تعمیر بود) این چک فقط اطلاعاتی است و
   `done(rolled_back)`.
5. `done(rolled_back, reason)`.
اگر `prev` وجود ندارد (کسی پاکش کرده) ← `done(failed, previous_lost)`؛ instance `failed` گزارش می‌شود.

### ۲.۶ جدولِ crash و بازیابی

بازیابی **مبتنی بر واقعیت** است: `Tick` برای هر journal با `phase≠done` دو container را با نام (`LocalName`،
`…-prev`) `Inspect` می‌کند و «فعلی» را با برچسبِ `platform.upgrade_key` از «قدیمی» تشخیص می‌دهد. جدول: crash بعد از…

| # | نقطهٔ crash | واقعیتِ روی دیسک/Docker | بازیابی | حالتِ نهایی |
|---|---|---|---|---|
| C0 | پیش از نوشتنِ journal | هیچ تغییری | فرمان خطا می‌گیرد/creator دوباره می‌فرستد | — |
| C1 | journal `stopping` نوشته شد، stop نشده | old running | ادامهٔ جلو: stop سپس STARTING (اگر targetِ image هنوز هست؛ وگرنه `done(rolled_back,image_not_present)`) | جدید سالم، یا old |
| C2 | وسطِ `Stop(old)` | old در حالِ خروج/exited | همان C1 (stop idempotent) | همان |
| C3 | old stop شد، journal هنوز `stopping` | old exited، نامِ `LocalName` | ادامهٔ جلو: rename → create → start | جدید سالم |
| C4 | `Rename(old→prev)` شد، create نشده | `-prev` هست، `LocalName` نیست | ساخت از specِ journal؛ سپس start | جدید سالم |
| C5 | create شد، start نشده (`created`) | `LocalName` با `upgrade_key`، exited/created | start سپس VERIFYING (deadline تازه از نو از زمانِ بازیابی) | جدید سالم |
| C6 | وسطِ VERIFYING | `LocalName` جدید running | دروازه از نو؛ `deadline` همان journal (حداکثر یک پنجرهٔ تازه اگر گذشته باشد) | سالم یا rollback |
| C7 | دروازه موفق، journal `committing` نوشته نشد | جدید running، prev هست | دروازه دوباره (سریع چون پایدار است) سپس commit | جدید |
| C8 | `committing`، prev حذف نشده/نیمه | prev هست یا نیست | remove اگر هست؛ سپس `done(succeeded)` | جدید |
| C9 | `rolling_back`، new هنوز running | new running، prev هست | stop(new) ← rename-failed ← rename(prev) ← start | old |
| C10 | `rolling_back`، new stop/renamed، prev هنوز نامِ `-prev` | `LocalName` نیست، `-prev` هست | rename(prev→LocalName)، start | old |
| C11 | `rolling_back`، prev همین حالا `LocalName` شد ولی start نشده | `LocalName` با برچسبِ قدیمی exited | start (Tick هم خودش می‌کرد) | old |
| C12 | سنگِ قبر در هر نقطه | هر چه باشد | journal پاک؛ `finish` همهٔ containerهای instance را جمع می‌کند؛ `done` ثبت نمی‌شود (instance رفته) | gone |
| C13 | host reboot در VERIFYING | `on-failure` روی reboot start نمی‌کند | `Tick` می‌بیند exited + journal ← C5/C6 | سالم یا rollback |

**ناتغییرها:** (۱) `Start(new)` فقط بعد از `exited`ِ old؛ (۲) `Start(old)` فقط بعد از `exited`/حذفِ new؛ (۳) هیچ مسیری
`Remove(prev)` را پیش از موفقیتِ دروازه انجام نمی‌دهد؛ (۴) تا journal `phase≠done` دارد `Tick` containerِ `LocalName` را
ریستارت نمی‌کند (بدون این، `Tick` پیش از ما old را بالا می‌آورد و دو پراسس یک توکن را poll می‌کردند).

### ۲.۷ تعامل با Tick، reconfigure و teardown

- `Tick` یک گذرِ جدید دارد (`upgradePass`، پس از `pendingPass`): برای هر journalِ باز، بازیابیِ §۲.۶ را زیرِ قفلِ
  instance اجرا می‌کند مگر اینکه `upgrading[inst]` (در حافظه) نشان دهد goroutineِ زنده‌ای دارد.
- `reconfigure` با journalِ باز → `upgrade_in_progress`. `upgrade` با reconfigureِ باز → `reconfigure_in_progress`.
- `reconfigure` بعد از upgrade: از `Inspect` می‌سازد، پس imageِ جدید حفظ می‌شود (برچسب‌ها کپی می‌شوند).
- `teardown` در هر نقطه برنده است (سنگِ قبر پیش از هر چیز، همان قاعدهٔ §۵ ADR-001).
- مرزِ ثبات: `Close()` agentd goroutineِ upgrade را cancel می‌کند؛ journal همه‌چیز را دارد و agentِ بعدی ادامه می‌دهد.

### ۲.۸ idempotency خلاصه

| درخواست | رفتار |
|---|---|
| همان key دوباره | `Duplicate:true` با وضعیتِ فعلی؛ هیچ کاری دوباره نمی‌شود |
| key دیگر، همان imageِ در حالِ اجرا | `AlreadyCurrent:true`؛ restart ندارد |
| key دیگر، upgrade دیگری در جریان | `upgrade_in_progress` |
| key دیگر، پس از `rolled_back` به همان target | مجاز (تلاشِ دوباره؛ تصمیمش با creator) |

---

## ۳. دروازهٔ سلامت (پارامترها)

از `product/v1`: `/healthz` روی `PRODUCT_HEALTH_ADDR` (۸۰۸۰)، ۲۰۰ فقط وقتی «واقعاً سرویس می‌دهد». قرارداد برای محصول‌ها:
`/healthz` تا **پایانِ startup** (اتصالِ DB، `getMe`/شروعِ poll، گرفتنِ قفل‌ها) ۵۰۳ بدهد. uploader امروز این را دارد
(`healthState.ready`، `Ping` به DB). دروازه فقط همین را می‌داند؛ «ربات پیام جواب می‌دهد» را نمی‌داند.

| پارامتر | env در agentd | پیش‌فرض | محدوده |
|---|---|---|---|
| پنجرهٔ کل از `Start(new)` | `UPGRADE_MONITOR` / `UpgradeRequest.MonitorSeconds` | ۱۲۰ s | ۳۰–۳۰۰ s |
| پایداری لازم (۲۰۰ِ پیاپی) | `UPGRADE_STABLE` | ۱۵ s | ۵–۶۰ s |
| دورهٔ probe | `UPGRADE_PROBE_EVERY` | ۱ s | ۰.۵–۵ s |
| مهلتِ هر probe | `PROBE_TIMEOUT` (موجود) | ۲ s | |
| مهلتِ `Stop` | `StopGraceSeconds` + ۵ s حاشیهٔ API | ۲۵ s | ثابت |
| پنجرهٔ سلامتیِ old پس از rollback | `UPGRADE_ROLLBACK_WAIT` | ۶۰ s | ۱۰–۱۲۰ s |

**قاعده:** موفق = از لحظهٔ اولین ۲۰۰، `UPGRADE_STABLE` ثانیهٔ پیاپی همهٔ probeها ۲۰۰ باشند، container همان ID و `running` بماند،
`RestartCount` تغییر نکرده، `OOMKilled=false`. هر ۵۰۳/timeout بعد از اولین ۲۰۰ و پیش از پایداری شمارنده را صفر می‌کند.

**شکستِ فوری (بدونِ انتظارِ پنجره):** exit با کد ۷۸ ← `config_invalid`؛ ۶۹ ← `unsupported`؛ هر exit/restart دیگر یا OOM ←
`crash_loop`. پایانِ پنجره: هرگز ۲۰۰ ندیده ← `unhealthy`؛ دیده ولی پایدار نشد ← `unstable`.
چرا `on-failure` را کنترل نکنیم؟ Docker containerِ جدید را تا `MAX_RESTARTS` ریستارت می‌کند و دروازه همین را «ناپایدار»
می‌خواند (`RestartCount` بالا) — تصمیم برای rollback با دروازه است نه با Docker.

---

## ۴. migrationِ دیتابیسِ مشترک

### ۴.۱ چرا expand-only

در طولِ rollout (و پس از آن، اگر rollback شود) نسخهٔ قدیمی و جدید **هم‌زمان** روی همان دیتابیس کار می‌کنند: اولین
instanceِ ارتقایافته schemaی را می‌بیند که ۹۹ تای دیگر هنوز با کدِ قدیمی از آن می‌خوانند. پس هر migration باید با
**نسخهٔ قبلیِ محصول** هم کار کند. rollback (خودکار یا دستی) هم همین را لازم دارد.

### ۴.۲ قاعده‌ها

مجاز در یک نسخه (**expand**):
- `CREATE TABLE`، `CREATE INDEX CONCURRENTLY` (فایلِ تک‌دستور با `-- migrate: no-transaction`، `IF NOT EXISTS`)،
  `ADD COLUMN` که **nullable است یا `DEFAULT` ثابت دارد** (PG ≥ ۱۱ بدونِ بازنویسیِ جدول)،
  `ADD CONSTRAINT … NOT VALID` سپس `VALIDATE CONSTRAINT` در فایلِ بعدی،
  `CREATE OR REPLACE FUNCTION` که امضا/معنای قدیمی را نمی‌شکند، تریگرِ جدید، `GRANT` به `uploader_app`.
- هر جدولِ جدید: `ENABLE`+`FORCE ROW LEVEL SECURITY`، policy بر پایهٔ `uploader_current_instance()`، و فایلِ
  `isolation_test.d/00NN_*.sql` (قانونِ موجودِ uploader؛ با runner تغییری نمی‌کند).

ممنوع در یک نسخه (**contract** — فقط در نسخه‌ای بعد، وقتی هیچ instanceی نسخهٔ قدیمی را اجرا نمی‌کند):
`DROP COLUMN/TABLE`، `RENAME`، `ALTER COLUMN TYPE`، `SET NOT NULL` روی ستونِ موجود، `ADD COLUMN … NOT NULL` بدونِ default،
کوتاه‌کردنِ enum/CHECK، تغییرِ معنای یک ستون، `DROP`ِ policy. خودِ runner آنها را **رد می‌کند** مگر فایل با پسوندِ
`_contract.sql` و خطِ `-- contract: requires >= <نسخه>` باشد؛ lint در تستِ uploader (§۱۲).

قفل: هر فایل با `SET LOCAL lock_timeout='5s'` و `statement_timeout='60s'` اجرا می‌شود (ALTER پشتِ یک transactionِ طولانیِ
رباتِ زنده صف نمی‌ماند و بقیه را هم معطل نمی‌کند)؛ خطای timeout = شکستِ job، قابلِ تکرار.

### ۴.۳ مثال‌ها

| می‌خواهیم | نسخهٔ N (expand) | نسخهٔ N+1 | نسخهٔ N+2 (contract) |
|---|---|---|---|
| ستونِ جدید `codes.note` | `ADD COLUMN note text` (nullable) | کد می‌خواند/می‌نویسد | — |
| تغییرِ نامِ `codes.title→name` | `ADD COLUMN name text`؛ کدِ N هر دو را می‌نویسد و `COALESCE(name,title)` می‌خواند | backfill (job جدا یا batch در کد)، فقط `name` را می‌خواند | `DROP COLUMN title` + `rollback_floor=N+1` |
| الزامی‌شدنِ `x` | `ADD COLUMN x … NOT VALID CHECK (x is not null)` | `VALIDATE CONSTRAINT` | (اختیاری) `SET NOT NULL` |
| جدولِ جدید | `CREATE TABLE` + RLS + grant + تستِ isolation | کد استفاده می‌کند | — |

در creator، نسخهٔ N+2 با `product_versions.rollback_floor_version_id = N+1` ثبت می‌شود: پس از آنکه migrationِ آن
روی حتی یک سرور موفق شد، هدفِ upgrade/rollback **قدیمی‌تر از floor** با `rollback_floor` رد می‌شود (§۵.۸).

### ۴.۴ چه چیز دیگری باید سازگار بماند

کلیدهای Redis، payloadهای NATS، و فرمتِ فایل‌های `PRODUCT_DATA_DIR` همین قاعده را دارند: نسخهٔ N باید چیزی را که N-1
نوشته بخواند و N-1 باید چیزی را که N نوشته نشکند. این در PR-checklistِ محصول می‌آید (بستهٔ ۳).

### ۴.۵ انتخاب: `job` در agentd، نه گامِ creator

**تصمیم: agentd فرمانِ `job` (kind=`migrate`) دارد؛ creator فقط آن را می‌فرستد و نتیجه را از heartbeat می‌خواند.**

دلیل‌ها:
1. **اعتبارنامه.** migration به نقشِ مالکِ schema نیاز دارد؛ نقشِ runtimeِ ربات (`uploader_login`، عضوِ `uploader_app`، بدونِ ALTER)
   عمداً نمی‌تواند. DSNِ مالک باید جایی باشد که فقط یک containerِ one-shot ببیند. `ENV_DIR` روی خودِ سرور همان جاست
   (`<product>.migrate.env`)؛ creator دیتابیسِ محصول‌ها را نمی‌بیند و نباید ببیند (CB-02/CB-03) — اگر creator اجرا می‌کرد یا
   باید DSNِ مالک را بشناسد، یا پراکسی بسازد.
2. **SQLِ دقیقِ همان نسخه.** migrationها داخل imageِ هدف embed هستند؛ اجرای همان image با همان digest تنها راهی است که
   «SQLی که تست شد = SQLی که اجرا شد» باشد. creator هیچ‌وقت image را نمی‌خواند (CB-01).
3. **سخت‌سازی بازاستفاده می‌شود:** allowlist، `CapDrop ALL`، read-only rootfs، حافظهٔ محدود، شبکهٔ `PRODUCT_NETWORK`.
4. **مشاهده‌پذیری یکسان:** وضعیتِ job در heartbeat می‌آید مثلِ وضعیتِ upgrade؛ بدونِ مسیرِ دومِ گزارش.

هزینه: یک فرمان و یک نوعِ container در agentd (reap، timeout). پذیرفته.

**تعاملِ per-server.** به‌جای «یک job برای کل دیتابیس»، creator **به‌ازای (نسخه، سرور)** job می‌فرستد
(`version_migrations`). چون runner با advisory lock و `schema_migrations` idempotent است، دومین اجرا روی همان دیتابیس چند
ثانیه و no-op است؛ و اگر روزی هر سرور دیتابیسِ خودش را داشت، طرح بدونِ تغییر درست می‌ماند. یک job در لحظه به‌ازای هر
(product, kind) روی هر سرور (`job_in_progress`).

### ۴.۶ job چطور اجرا می‌شود (agentd)

- پذیرش: auth، `Validate`، imageِ هدف در allowlist و روی ماشین، کلید تکراری ← `Duplicate`.
  حافظه فقط با `DEFAULT_MEMORY_MB` چک می‌شود؛ ظرفیتِ instance نمی‌گیرد.
- container: نام `job-<sha256(key)[:24]>`؛ برچسب‌ها `platform.managed=true`، `platform.job=migrate`،
  `platform.job_key`، `platform.product`، `platform.version`، `platform.artifact_ref` (بدونِ `platform.instance` — `Tick` کانتینرِ
  job را در گذرِ جداگانه‌اش مدیریت می‌کند و warnِ «instance label» نمی‌دهد).
- `Spec` سه فیلدِ جدید می‌گیرد که **فقط کدِ agent** پر می‌کند (نه درخواست): `Cmd []string` (`["migrate"]`)،
  `OneShot bool` (RestartPolicy `no`، چون `on-failure:0` در Docker یعنی نامحدود)، `NoData bool` (بدونِ bind). بقیهٔ قالب
  (user، caps، rootfs read-only، tmpfs، شبکه، لاگ) همان `DESIGN.md §۳`.
- env: `base.env` ← `<product>.env` ← **`<product>.migrate.env`** (فقط job؛ `PRODUCT_MIGRATE_DSN`، اختیاری
  `PRODUCT_MIGRATE_LOCK_TIMEOUT`) ← `PRODUCT_ID`، `PRODUCT_VERSION`، `PRODUCT_JOB=migrate`. `PRODUCT_MIGRATE_DSN`،
  `PRODUCT_JOB` و `PRODUCT_MIGRATE_LOCK_TIMEOUT` در `reservedEnv` اضافه می‌شوند تا هیچ فایلِ instance نتواند آنها را بگذارد؛ و
  **`<product>.migrate.env` برای instance هرگز خوانده نمی‌شود**.
- مهلت: `TimeoutSeconds` (پیش‌فرض ۶۰۰)؛ بعدش kill و `timeout`. خروج: ۰ → `succeeded`؛ ۷۸ → `config_invalid`؛ ۷۵ → `locked`؛
  OOM → `killed`؛ ۱ و بقیه → `migrate_failed`. دلیل هرگز خطِ لاگ نیست (G-35).
- بعد از پایان container یک ساعت می‌ماند (لاگِ اپراتور) و در `Heartbeat.Jobs` گزارش می‌شود؛ بعد reap می‌شود.
  بازیابی بعد از restartِ agentd: از روی listِ containerها با برچسبِ `platform.job` (بدونِ فایل).

### ۴.۷ runnerِ migration در محصول (convention، `product/v1/migrate.go`)

`<entrypoint> migrate`: بدونِ `FromEnv` (job نه instance است) ← `MigrateFromEnv` ← اتصال با `PRODUCT_MIGRATE_DSN` ←
`pg_advisory_lock(MigrateLockKey(product))` با timeout (`ExitMigrateBusy=75`) ← ساخت `schema_migrations(version, checksum,
applied_at)` ← برای هر فایلِ embedشده به ترتیب: اگر اعمال شده و checksum فرق دارد **توقف** (فایلِ اعمال‌شده را کسی تغییر داده)؛
اگر اعمال نشده: تراکنش { `SET LOCAL lock_timeout/statement_timeout`، اجرای فایل، insert در `schema_migrations` } ← unlock ← exit 0.

نکتهٔ uploader: فایل‌های ۰۰۰۱–۰۰۱۴ خودشان `begin;…commit;` دارند و در devstack/prod قبلاً با `psql` اعمال شده‌اند. پس:
`migrate baseline --through 0014` (دستور دوم، دستی، فقط یک بار) آنها را بدونِ اجرا در `schema_migrations` ثبت می‌کند (با checksum)؛
فایل‌های **بعد از ۰۰۱۴** نباید `begin/commit` داشته باشند (runner تراکنش را خودش می‌گذارد؛ lint تست می‌کند).
`isolation_test.d/`، `run_isolation.sh` و نامِ فایل‌ها دست‌نخورده می‌مانند؛ `//go:embed 0*.sql` در یک پکیجِ جدید
`migrations/embed.go` فقط فایل‌های ریشه را می‌گیرد، نه `isolation_test.d`.

---

## ۵. creator: مدلِ rollout

### ۵.۱ جدول‌ها (migration `creator/migrations/0017_upgrades.sql`، additive)

```sql
alter table products         add column migrates boolean not null default false;
alter table product_versions add column rollback_floor_version_id text references product_versions(id);

-- آخرین گزارشِ agent، تا runner بتواند از heartbeat تصمیم بگیرد (بدونِ query به agent).
alter table instances
    add column prev_version_id     text references product_versions(id),
    add column upgraded_at         timestamptz,
    add column upgrade_key         text,
    add column upgrade_phase       text,
    add column upgrade_outcome     text,
    add column upgrade_reason      text,
    add column upgrade_reported_at timestamptz;      -- ساعتِ agent

create table rollouts (
    id              text primary key,
    key             text not null unique,            -- idempotency (فرم/تمدید)
    kind            text not null check (kind in ('fleet','single','renewal','rollback')),
    product_id      text not null references products(id),
    from_version_id text references product_versions(id),   -- فیلتر؛ null = هر نسخهٔ قدیمی‌تر
    to_version_id   text not null references product_versions(id),
    batch_size      int  not null default 1 check (batch_size between 1 and 50),
    include_grace   boolean not null default false,
    allow_downgrade boolean not null default false,
    state           text not null default 'running'
                    check (state in ('running','paused','completed','aborted','stopped')),
    paused_by       text check (paused_by in ('operator','failure')),
    pause_note      text,
    created_by      text not null,
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now(),
    finished_at     timestamptz,
    constraint paused_says_why     check ((state = 'paused') = (paused_by is not null)),
    constraint finished_has_a_time check ((state in ('completed','aborted','stopped')) = (finished_at is not null)),
    constraint a_move_is_a_move    check (from_version_id is distinct from to_version_id)
);
-- یک rolloutِ fleetِ باز به‌ازای محصول. single/renewal/rollback آزادند (سقفشان یک آیتمِ in-flight به‌ازای instance است).
create unique index rollouts_one_open_fleet_per_product on rollouts (product_id)
    where kind = 'fleet' and state in ('running','paused');

create table rollout_items (
    id              text primary key,
    rollout_id      text not null references rollouts(id),
    instance_id     text not null references instances(id),
    server_id       text references servers(id),
    from_version_id text not null references product_versions(id),
    to_version_id   text not null references product_versions(id),
    state           text not null default 'pending'
                    check (state in ('pending','upgrading','done','rolled_back','failed','skipped')),
    reason          text,
    attempt         int  not null default 0,          -- تعدادِ ارسال‌های فرمان (تشخیصی)
    agent_key       text,                             -- 'up:<id>'
    phase           text,
    started_at      timestamptz,
    finished_at     timestamptz,
    updated_at      timestamptz not null default now(),
    unique (rollout_id, instance_id),
    constraint upgrading_has_a_key   check (state <> 'upgrading' or (agent_key is not null and started_at is not null)),
    constraint final_has_a_time      check ((state in ('done','rolled_back','failed','skipped')) = (finished_at is not null))
);
-- دو upgradeِ هم‌زمان روی یک instance غیرممکن است.
create unique index rollout_items_one_inflight_per_instance on rollout_items (instance_id) where state = 'upgrading';
create index rollout_items_pending_idx on rollout_items (rollout_id, id) where state = 'pending';

create table version_migrations (
    version_id  text not null references product_versions(id),
    server_id   text not null references servers(id),
    key         text not null,
    state       text not null check (state in ('pending','running','succeeded','failed')),
    reason      text,
    requested_at timestamptz not null default now(),
    finished_at  timestamptz,
    primary key (version_id, server_id)
);

create table upgrade_notices (
    item_id     text primary key references rollout_items(id),
    claimed_at  timestamptz not null,
    sent_at     timestamptz,
    gave_up_at  timestamptz,
    gave_up_why text,
    constraint sent_or_gave_up_not_both check (sent_at is null or gave_up_at is null)
);
```

- `subscriptions.version_id` معنا عوض می‌کند، نه ساختار: «نسخه‌ای که مشتری **مستحق** است». `instances.version_id`: «نسخه‌ای که
  **اجراست**». تفاوتشان همان `Instance.PlanVersion` در قرارداد است.
- ترتیبِ نسخه‌ها = `(created_at, id)` در محدودهٔ یک محصول (**محدودیتِ آگاهانه:** backportی که بعد از ۱.۴ ثبت شود «جدیدتر» است؛
  rolloutِ آن باید `from_version` بدهد. §۱۴).
- چک‌کنندهٔ `invariants_test.sql` موجود باید برای constraintهای جدید گسترش یابد.

### ۵.۲ ماشینِ حالتِ rollout

```
            start                 failure policy (اولین rolled_back/failed)
 (none) ───────────▶ running ─────────────────────────────────────────────▶ paused(failure)
                      │  ▲  pause(op)            resume(op)                   │
                      │  └──────────────── paused(operator) ◀── pause(op) ────┤ resume
                      │                                                       ▼
                      │ همهٔ آیتم‌ها final                                 running
                      ├─ هیچ failed/rolled_back ───────────────▶ completed
                      ├─ failed/rolled_back داشت (آخرین آیتم) ──▶ stopped
                      └─ abort(op) (از running/paused) ─▶ aborted [pendingها → skipped(aborted)؛ upgradingها تمام می‌شوند]
```
- `pause`: آیتمِ جدید شروع نمی‌شود؛ آنهایی که `upgrading` اند تا پایان می‌روند (قطعِ وسطِ کارِ agent معنایی ندارد).
- `resume` روی rolloutی که با failure pause شده مجاز است (اپراتور نگاه کرده)؛ روی غیرِ paused → `rollout_not_paused`.
- حالتِ پایانی را هر loop از شمارنده‌ها حساب می‌کند (idempotent)؛ `aborted` بعد از اتمامِ آخرین `upgrading` به `finished_at` می‌رسد.
- single/renewal/rollback یک آیتم دارند؛ شکستشان rollout را `stopped` می‌کند (pause بی‌معنی است).

### ۵.۳ ماشینِ حالتِ آیتم

```
pending ──claim(tx)──▶ upgrading ──agent: succeeded──▶ done        (tx: instances.version_id، prev_version_id، upgraded_at، notice)
   │                      │ ├────agent: rolled_back───▶ rolled_back (+ pause اگر fleet)
   │                      │ ├────agent: failed ───────▶ failed      (+ pause)
   │                      │ ├────refused / deadline ──▶ failed
   │                      │ └────instance_gone ───────▶ skipped(instance_removed)
   └─ نااهل در نوبتش ─────▶ skipped(reason)
   └─ موقتاً نشدنی ───────▶ pending با reason=waiting_* (سرور ساکت / image نیست / migration در جریان)
```

### ۵.۴ runner (در creatord؛ هر `ROLLOUT_EVERY`=۳ ثانیه؛ چند replica امن)

همهٔ حالت در Postgres است؛ هیچ goroutine/کلیدی فقط در حافظه نمی‌ماند.

1. **resolve** — برای هر آیتمِ `upgrading`: `instances.upgrade_key == item.agent_key`؟
   - `phase=done`: `succeeded` ← تراکنشِ واحد { آیتم `done`؛ `instances.version_id=to`، `prev_version_id=from`، `upgraded_at`؛
     `upgrade_notices` (اگر kind ≠ rollback و to جدیدتر) }؛ `rolled_back`/`failed` ← آیتم + (fleet) `rollouts.state='paused', paused_by='failure',
     pause_note='<instance>: <reason>'`؛ همه در یک تراکنش.
   - در جریان: `phase` را به آیتم کپی کن (برای UI).
   - گزارشی نیست و `now - started_at > ITEM_DEADLINE` (۱۰ دقیقه): یک `status` مستقیم به agent؛ کلید همخوان بود از آن استفاده؛ وگرنه
     `failed(agent_silent)` + pause. سرورِ بی‌پاسخ (no responders) → `failed(server_unreachable)`.
   - بعد از `ITEM_RESEND` (۳۰ ثانیه) بی‌گزارش: فرمان با **همان کلید** دوباره (idempotent؛ `attempt++`).
2. **advance** — برای هر rolloutِ `running`: `slots = batch_size − |upgrading|`. با
   `select … from rollout_items … where state='pending' order by id for update skip locked limit slots` آیتم‌ها گرفته می‌شود.
   هر آیتم **بازبررسی** می‌شود (وضعیتِ instance از زمانِ snapshot عوض شده):
   - `desired≠running` ← `skipped(not_running)`؛ `removed` ← `skipped(instance_removed)`.
   - نسخه‌اش `to` است ← `skipped(already_current)`؛ `from` فیلتر دارد و نیست ← `skipped(superseded)`.
   - در grace و rolloutِ fleet با `include_grace=false` ← `skipped(not_running)` (§۵.۶).
   - سرور heartbeatِ تازه ندارد ← `pending` با `waiting_server`. image در `Heartbeat.Images` نیست ← `pending` با `waiting_image`.
   - `products.migrates` و `version_migrations(to, server)` موفق نیست ← job را می‌فرستد (اگر نبود row `pending` می‌سازد)، آیتم `pending/waiting_migration`
     می‌ماند؛ شکستِ job ← آیتم `failed(migration_failed)` + pause.
   - اهل است ← `update … set state='upgrading', agent_key='up:'||id, started_at=now(), attempt=1` و **commit**؛ **بعد** فرمان به agent
     (ضبط پیش از عمل، همان اصلِ saga). اگر ارسال شکست خورد آیتم `upgrading` می‌ماند و مرحلهٔ ۱ دوباره می‌فرستد.
3. **finish** — rolloutهای `running/paused` که pending/upgrading ندارند ← `completed` یا `stopped`.

مجموعهٔ ورودی (snapshot): در `rollout.start` تراکنش آیتم‌ها را از `instances ⨝ subscriptions` می‌سازد: محصولِ برابر، `desired='running'`،
نسخه ≠ `to` (و `= from` اگر داده شده)، `to` جدیدتر از نسخهٔ جاری مگر `allow_downgrade`؛ ترتیب: ابتدا instanceهای `healthy`، سپس بقیه،
در هر گروه قدیمی‌ترین نسخه اول؛ خالی ← `nothing_to_upgrade`.

### ۵.۵ تمدید

`store.Renew` (همان تراکنش، بعد از capture و تکمیلِ purchase) تغییر می‌کند:
1. `subscriptions.version_id = plan version` (مثل حالا) — **مستحق‌بودن**.
2. **حذف** `update instances set version_id = …` (باگِ §۱).
3. اگر `instances.desired='running'` و `instances.version_id ≠ sub.version_id` و `sub.version_id` جدیدتر است و آیتمِ `upgrading` یا
   rolloutِ `renewal`ِ بازِ دیگری برای آن instance نیست ← `insert rollouts(kind='renewal', key='renewal:'||purchase_id, created_by='renewal', batch 1)` و یک
   آیتم `pending`.

اگر upgrade شکست خورد: ربات با نسخهٔ قدیمی (سالم) ادامه می‌دهد؛ `Instance.Upgrade` و صفحهٔ «نسخه‌ها» شکست را نشان می‌دهند؛ `PlanVersion ≠ Version`
باقی می‌ماند؛ اپراتور با `instance.upgrade` دوباره می‌فرستد. پول برنمی‌گردد (تمدید یعنی زمان، و زمان داده شده).
instanceِ suspended: آیتم ساخته نمی‌شود؛ هر `Want(running)` بعدی (resume اپراتور) همین چک را اجرا می‌کند (`EnqueueCatchUp`).

### ۵.۶ وضعیتِ instance: چه کسی شامل می‌شود

| حالتِ instance | رفتار | چرا |
|---|---|---|
| active، `desired=running` | شامل | |
| **grace** (`desired=running`) | شاملِ rolloutِ fleet فقط با `include_grace=true` (پیش‌فرض panel: تیک‌خورده برای امنیتی‌ها)؛ تمدید/تک‌upgrade همیشه | ربات هنوز سرویس می‌دهد؛ ولی چند روز بعد حذف می‌شود، پیش‌فرضِ محتاط ریسک نمی‌گیرد |
| **suspended** (`desired=stopped`) | **همیشه skip** (`not_running`) | upgrade یک container **start** می‌کند؛ هیچ‌چیز جز resumeِ اپراتور نباید رباتِ suspended را روشن کند |
| `removed`/lapsed | skip (`instance_removed`) | |
| crash-loop/`failed` ولی `desired=running` | شامل | upgrade اغلب خودِ تعمیر است؛ rollback همان وضعیتِ قبل را برمی‌گرداند (§۲.۵ گام ۴) |
| heartbeat کهنه | `pending/waiting_server` | نه شکست؛ سرور برگردد ادامه می‌یابد |

### ۵.۷ rollback دستی

`instance.rollback` ← rolloutِ `kind='rollback'`، target = `prev_version_id` (باید ست باشد: `no_previous_version`)،
`allow_downgrade` ضمنی، چک‌ِ `rollback_floor`، آیتم `upgrading` در جریان ← `instance_upgrading`. پس از موفقیت: `version_id=prev`,
`prev_version_id=قبلاً-اجراشده` (پینگ‌پنگ ممکن)، **بدونِ** اطلاعیه به مشتری. این یک upgradeِ عادی به imageِ قدیمی است
(containerِ prev بعد از commit حذف شده)؛ پس imageِ قدیمی باید روی سرور و در allowlist بماند (§۹).

### ۵.۸ `rollback_floor`

نسخه‌ای که ستونی را حذف کرده (contract) `rollback_floor_version_id=F` دارد. هر target `T` (upgrade/rollback/rollout) رد می‌شود
(`rollback_floor`) اگر نسخه‌ای `V` با `floor(V)>T` وجود داشته باشد که `version_migrations` موفق برایش ثبت شده. یعنی به محضِ اجرای
migrationِ contract، بازگشت به پیش از floor بسته است.

### ۵.۹ اطلاع‌رسانی به مشتری

پس از `done` (kind ∈ fleet/single/renewal، نه rollback) یک ردیف `upgrade_notices` با همان الگوی claim-before-send از
`internal/notify` (یک sweeper جدید که `Sender`/`classify`/`chatID` همان بسته را بازاستفاده می‌کند؛ claim = `insert … on conflict do nothing`؛
شکستِ موقت claim را می‌گیرد؛ blockِ کاربر = `gave_up`). متن کوتاه (فارسی، مثل نوتیفیکیشن‌های موجود):
«ربات «{title}» به نسخهٔ {version} به‌روز شد. اگر چیزی عوض شده بود که انتظار نداشتید، به پشتیبانی بگویید.» روی rollback یا failure **هیچ پیامی**.

### ۵.۱۰ APIها و نقش‌ها

subjectها و انواع: `creator/v1/rollout.go`. همه `operator(caller)` را چک می‌کنند (مثلِ `AdminSlots`). نقش‌های NATS: `panel` همه را می‌پرسد،
`creator` همه را در queue جواب می‌دهد، **هیچ ربات و محصولی** هیچ‌کدام را ندارد (تست: `TestNoBotRoleHoldsAnyAdminSubject`،
`TestOnlyThePanelAsksTheRolloutSubjectsAndCreatorAnswersThem`، و `TestOnlyCreatorUpgradesAndOnlyThePanelStartsRollouts` روی nats-server واقعی).
فقط `creator` روی `svc.v1.agent.*.upgrade` و `*.job` publish می‌کند.

---

## ۶. تعامل با heartbeat، placement و reconciler

- **heartbeat** → `fleet.Heartbeat`: برای هر `InstanceStatus.Upgrade != nil` یک `ReportUpgrade` که ستون‌های `instances.upgrade_*` را با همان
  گاردِ ساعتِ agent (`at` قدیمی‌تر دور ریخته می‌شود) می‌نویسد. `Heartbeat.Jobs` ← `version_migrations`.
- در حینِ upgrade agent `Observed=provisioning` می‌گوید (نه `stopped`/`failed`)، پس `Instance.Health` = converging و هیچ هشداری نیست؛
  فقط `Outcome=failed` (هیچ‌کدام سالم نیست) `Observed=failed` می‌شود.
- **placement:** upgrade جایگاه عوض نمی‌کند و ظرفیت نمی‌خواهد (stop-first). `used` فقط containerهای بدونِ `platform.role` را می‌شمارد؛
  `-prev` و `-failed` متوقف‌اند و حافظه رزرو نمی‌کنند. `Draining` مانع نیست.
- **reconciler** (`fleet.Reconcile`): تنها کارش teardownِ lapsed است؛ **drift نسخه را اصلاح نمی‌کند** و هرگز نباید با upgrade بجنگد. قواعد:
  (۱) اگر آیتمِ `upgrading` داشته باشد و lapsed شود، teardown برنده است (agent: سنگِ قبر، آیتم → `skipped(instance_removed)`).
  (۲) `Report` عادی `version_id` را عوض نمی‌کند. (۳) اختلافِ `InstanceStatus.ArtifactRef` با artifactِ `instances.version_id` بدونِ آیتمِ در جریان فقط
  `drift` در صفحهٔ نسخه‌ها نشان داده می‌شود، هیچ اقدامی نیست.
- `saga` (خرید تازه) به نسخهٔ فعلیِ پلن provision می‌کند؛ اگر `products.migrates` باشد و migration برای آن سرور موفق نشده، خرید باید
  `waiting` شود — **بسته‌ٔ ۲ این را با همان مسیر job پوشش می‌دهد** (یا انتشارِ نسخه تا prepare ممنوع است؛ §۱۵ سومین بند).

---

## ۷. زمانِ قطعی به‌ازای هر ربات

| مرحله | معمول | بدترین (موفق) |
|---|---|---|
| `Stop(old)` (SIGTERM، محصول خودش تمام می‌کند) | ۱–۳ s | ۲۰ s (سپس SIGKILL) |
| rename + create + start | ۰.۵–۲ s | ۵ s |
| startup تا `/healthz`=۲۰۰ (DB، `getMe`) | ۲–۶ s | ۶۰ s (سقفِ عملی پیش از `unhealthy`) |
| پایداری ۱۵ s | **قطعی نیست** (ربات سرویس می‌دهد) | |
| **جمع (قطعی)** | **≈ ۵–۱۰ s** | **≈ ۸۵ s** |
| rollback (imageِ جدیدِ کاملاً خراب) | crash: ≈ ۲۰+۲+(تشخیصِ ≤۲ s)+۲۰+۵ ≈ ۵۰ s | ≈ ۲۰+۵+۱۲۰+۲۰+۵ ≈ **۱۷۰ s** |

نرخ‌ها: یک rolloutِ ۲۰۰ رباتی با batch=۵ ≈ ۴۰ دسته × (≈۳۰ s) ≈ ۲۰ دقیقه؛ هر ربات فقط ≈ ۱۰ s قطع. اولین آیتمِ خراب rollout را pause می‌کند؛
در بدترین حالت `batch` ربات برای ≈ ۳ دقیقه پایین‌اند، نه کلِ ناوگان.

---

## ۸. جدولِ شکست‌ها

| شکست | چه می‌شود | کی/چطور دیده می‌شود |
|---|---|---|
| imageِ هدف در allowlist نیست | agent رد می‌کند: `image_not_allowed` ← آیتم `failed(refused)` + pause | آیتم + pause_note |
| imageِ هدف روی سرور نیست | creator پیش از ارسال تشخیص می‌دهد: `pending/waiting_image` (heartbeat.Images)؛ اگر به‌هرحال رسید: `image_not_present` | آیتم pending با reason |
| migration شکست | job `failed(migrate_failed/locked/timeout/…)`؛ هیچ instanceی ارتقا نمی‌یابد؛ fleet pause | `VersionServer.Migration=failed` + reason |
| migrationِ ناسازگار با نسخهٔ قدیمی (خطای انسانی) | runtime نمی‌تواند تشخیص دهد؛ ربات‌های قدیمی روی schema خطا می‌دهند و rollback کمکی نمی‌کند. **فقط lint (§۴.۲) و بازبینی جلویش را می‌گیرد** | بزرگ‌ترین ریسکِ باقی‌مانده؛ پس `pause-on-first-failure` و batch=۱ برای نسخه‌های دارای migration |
| containerِ جدید exit ۷۸/۶۹ | rollback فوری `config_invalid`/`unsupported` | آیتم `rolled_back` |
| جدید crash/restart | rollback `crash_loop` | همان |
| جدید ۵۰۳ تا پایانِ پنجره | rollback `unhealthy`/`unstable` | همان |
| `Stop(old)` شکست | هیچ تغییر؛ `rolled_back(stop_failed)` | آیتم |
| `Create/Start(new)` شکست | rollback `start_failed` | آیتم |
| old پس از rollback سالم نشد | `failed(rollback_unhealthy)`؛ instance `failed` | آیتم `failed` + health=unhealthy |
| prev گم شده | `failed(previous_lost)` | همان |
| agentd restart وسطِ کار | §۲.۶ | بدونِ اقدامِ دستی |
| agentd/سرور تا ساعت‌ها پایین | آیتم `upgrading` تا `ITEM_DEADLINE` سپس `failed(agent_silent)` + pause؛ هنگامِ بازگشت agent journal را ادامه می‌دهد و گزارشِ بعدی آیتم را تصحیح نمی‌کند (آیتم final است) — اپراتور وضعیتِ واقعی را در `Instance.Upgrade`/نسخه می‌بیند | pause_note |
| دو creatord هم‌زمان | `skip locked` + ایندکس‌های یکتا + کلیدِ فرمان | بی‌اثر |
| ارسالِ دوبارهٔ فرمان | `Duplicate:true` | بی‌اثر |
| teardown وسطِ upgrade | سنگِ قبر برنده | آیتم `skipped(instance_removed)` |
| تمدیدِ هم‌زمان با rolloutِ fleet | ایندکسِ in-flight یکی را `pending` نگه می‌دارد؛ دومی `already_current` می‌شود | |
| خطای NATS هنگام ارسال | آیتم `upgrading` می‌ماند، resend با همان کلید؛ بعد از `ITEM_DEADLINE` `server_unreachable` | |
| نسخهٔ نامعتبر/محصولِ اشتباه | `wrong_product` / `version_not_released` پیش از ساختنِ rollout | خطا به اپراتور |
| restartِ ربات توسط Docker در پنجره | `crash_loop` | rollback |

---

## ۹. imageها و allowlist

گردشِ کارِ انتشار (هر نسخه):
1. build → push/`docker load` روی **همهٔ** سرورهایی که instance دارند.
2. digest به `ALLOWED_IMAGES` **هر** agent اضافه و agentd restart می‌شود (restart امن است: §۲.۶؛ خروجیِ heartbeat برای چند ثانیه قطع می‌شود).
   *پیشنهادِ اختیاری برای بستهٔ ۱:* reloadِ `ALLOWED_IMAGES` با SIGHUP تا این restart لازم نباشد.
3. نسخه در creator ثبت (`product_versions`: `released=false`، `artifact_ref`) و `migrates` و `rollback_floor` ست می‌شود.
4. «آماده‌سازی» (`admin.version.prepare`): job روی سرورها؛ `VersionInfo.Servers[]` می‌گوید image و migration کجا حاضر است.
5. rollout.

قواعد: digestِ قدیمی را **تا وقتی هر instanceی روی آن است یا rollback ممکن است** از allowlist و از دیسک حذف نکنید. container `-prev` تا پایانِ
rollout image را از `docker image prune` محافظت می‌کند؛ پس از آن نگه‌داری آخرین N نسخه سیاستِ اپراتور است. `Heartbeat.Images` (حاضر ∩ مجاز)
همان است که placement و runner می‌خوانند — حالا دو نسخه هم‌زمان در آن‌اند.

---

## ۱۰. آنچه اپراتور می‌بیند

صفحهٔ «نسخه‌ها و به‌روزرسانی» (`/admin/versions`، panel):
- **کارت به‌ازای محصول:** جدولِ نسخه‌ها (نسخه، `Latest`، released، تعدادِ instance، چندتا سالم، سرورها: image دارد؟ migration؟) و شمارندهٔ «عقب» (`Behind`).
- دکمهٔ «آماده‌سازی نسخه»، «شروع به‌روزرسانی» (فرم: from، to، batch، include grace، تأییدِ تعدادِ ربات‌های هدف).
- **rolloutِ فعال:** نوار پیشرفت (done/upgrading/pending/rolled_back/failed/skipped)، لیستِ زندهٔ آیتم‌ها با `phase` (stopping/starting/verifying…) و reason،
  دکمه‌های pause/resume/abort، بنرِ زردِ «pause شد: `inst:…`: `unhealthy`».
- **لیستِ instanceها** با نسخهٔ اجرا و ستونِ `prev`، دکمه‌های «ارتقا به…» و «بازگشت به قبلی».
- تاریخچهٔ rolloutها (همه‌ٔ kindها، با فیلتر instance — تمدیدهایی که شکست خوردند اینجا پیدا می‌شوند).
- صفحهٔ ربات (مشتری) نسخهٔ اجرا (`Version`) و در صورتِ `PlanVersion≠Version`: «به‌روزرسانی در انتظار» را نشان می‌دهد؛ دکمه‌ای برای مشتری **نیست** (این نسخه).

لاگِ agent: `upgrade accepted/phase/outcome` با instance، key، target، reason (بدونِ env/settings). containerِ `-failed` برای `docker logs`.

---

## ۱۱. فرمان‌ها و فیلدهای قرارداد (مرجعِ سریع)

`agent/v1`: `CmdUpgrade`، `CmdJob`؛ `UpgradeRequest/Reply/Phase/Outcome/Status`؛ `InstanceStatus.Upgrade`؛ `JobRequest/Reply/State/Status`؛
`Heartbeat.Jobs`؛ reasonهای `UpgradeReason*`، `JobReason*`، `Reason*`.
`creator/v1`: ده subject (`SubjAdminVersions … SubjAdminInstanceRollback`)؛ `StartRollout`، `RolloutAction`، `UpgradeInstance`،
`RollbackInstance`، `PrepareVersion`؛ `Rollout`، `RolloutItem`، `RolloutCounts`، `RolloutDetail`، `ProductVersions`؛ `Instance.PrevVersion`،
`Instance.Upgrade`؛ reasonهای `Reason*` و `ItemReason*`.
`product/v1`: `MigrateArg`، `IsMigrate`، `EnvJob`، `EnvMigrateDSN`، `EnvMigrateLockTimeout`، `ExitMigrateBusy`، `MigrateLockKey`، `MigrateFromEnv`.

همهٔ تغییرها additive‌اند (PC-01): heartbeatِ agentی که این فیلدها را ندارد هنوز decode و validate می‌شود (تست دارد).

---

## ۱۲. برنامهٔ تست

### unit (runtimeِ ساختگی، `-race`)
- **agentmanager:** هر ردیفِ جدولِ §۲.۶ (C1–C13) با fault injection در `runtime/fake` (شکست/crash پس از هر عملِ Runtime، سپس agentِ جدید روی همان `DATA_ROOT`)؛
  نامتغیرها: هیچ‌وقت دو container running برای یک instance، `Start(old)` پیش از exitِ new ندارد، `Remove(prev)` پیش از gate ندارد؛
  idempotency (§۲.۸)؛ Tick ریستارت نمی‌کند؛ teardown در هر فاز برنده است؛ reconfigure/upgrade تداخل؛ gate (۲۰۰ پایدار، ناپایدار، exit 78/69، restart)
  با ساعتِ ساختگی؛ `memory_mb` افزایشی؛ جمعِ containerهای role در teardown؛ job: پذیرش، exit codeها، timeout، reap، دوباره‌بودن، `job_in_progress`،
  `<product>.migrate.env` فقط برای job و `PRODUCT_MIGRATE_DSN` در reservedEnv؛ `Spec.OneShot/NoData/Cmd` در `docker_test` با httptest.
- **creator:** SQL (`invariants_test.sql` گسترش‌یافته: constraintهای §۵.۱)؛ runner با storeِ واقعی + agentِ ساختگی: claim بدونِ دوبار-ارسال، crash بین commit و ارسال (resend با همان کلید)،
  resolve از heartbeat، pause-on-first-failure، batch، abort (upgradingها تمام می‌شوند)، resume، eligibility (suspended/grace/removed/stale)،
  `store.Renew` (دیگر `instances.version_id` را عوض نمی‌کند + آیتمِ renewal + تکرار با همان purchase)، `rollback_floor`، rollbackِ دستی، notice (یک‌بار، بلاک‌شده = gave_up، rollback = هیچ)،
  `Reconcile` در حینِ upgrade، handlerهای API (authz، idempotency، reasonها).
- **contracts / nats:** (انجام شد) `go test ./...` در `platform-contracts` و `platform-nats` (شاملِ روی nats-server واقعی).
- **uploader:** runner (قفل، checksum، baseline، rollback تراکنش، `no-transaction`)، lint قواعد expand-only روی همهٔ فایل‌ها، و اینکه `run_isolation.sh` همچنان بعد از runner سبز است.
- **panel:** handlerهای hub (کلمپِ پارامتر، 400 برای state ناشناخته، فقط ادمین) و اسکرین‌شات‌هارنس (`laneA_shot.py`).

### Dockerِ واقعی (`AGENT_TEST_DOCKER=1`)
upgrade واقعی بین دو imageِ `nats:2.10-alpine` / یک imageِ کوچکِ health؛ rename/create/start/stop واقعی؛ `kill -9 agentd` بین فازها؛ job one-shot با exit codeهای گوناگون؛ proxyِ سوکت اجازهٔ `rename` می‌دهد.

### E2E devstack + imageِ عمداً خراب
imageِ `brokenprobe` (باینریِ کوچک در `devstack/cmd/brokenprobe`، حالت‌ها: `exit78`، `never-healthy`، `healthy-then-die`، `healthy`):
1. خرید uploader (نسخهٔ ۱)، تأیید ربات سالم است.
2. نسخهٔ ۲ (همان باینری + migrationِ expand) ← prepare ← rolloutِ batch=۱ ← `done`، `instances.version_id=۲`، notice به chatِ faketg، ربات پاسخ می‌دهد، نامِ container/URL ثابت.
3. نسخهٔ ۳ = `never-healthy` ← `rolled_back(unhealthy)`، ربات با ۲ سالم، `instances.version_id=۲`، rollout `paused(failure)`، بدونِ notice، containerِ `-failed` موجود.
4. `healthy-then-die` ← `crash_loop`/`unstable`؛ `exit78` ← فوری `config_invalid`.
5. `kill` agentd وسطِ upgrade ← همگرایی؛ `docker ps` هیچ‌وقت دو container.
6. تمدیدِ یک instance با پلنِ تازه ← آیتمِ renewal ← upgrade خودکار؛ تمدید با نسخهٔ خراب ← ربات می‌ماند، اپراتور شکست را می‌بیند.
7. rollbackِ دستی؛ `rollback_floor` با نسخهٔ contract.
8. migration: فایلی که شکست می‌خورد ← هیچ instanceی ارتقا نمی‌یابد.

---

## ۱۳. تقسیمِ پیاده‌سازی (۴ بستهٔ موازی + ۱ ترتیبی)

قراردادها و roleها آماده‌اند و **ثابت**؛ بسته‌ها فقط پیاده‌سازی می‌کنند. تغییرِ قرارداد = بازگشت به بازبینی. هر بسته فقط فایل‌های خودش.

### بستهٔ ۱ — agentmanager (مالک: `agentmanager/**`)
- `internal/runtime/runtime.go`: `Rename`; `Spec.Cmd`, `OneShot`, `NoData`؛ `State` ← دیدنِ `Labels`/نام (موجود).
- `internal/runtime/fake`: `Rename`، fault injection (شکست/crashِ مصنوعی پس از N امین عمل).
- `internal/docker/docker.go`: `Rename`، `RestartPolicy no`، بدونِ `Binds` برای `NoData`، `Cmd` در create.
- `internal/agent/upgrade.go` (جدید): پذیرش، goroutine، journal، gate، rollback، بازیابی (`upgradePass`)؛ `job.go` (جدید)؛ `upgrade_journal.go` (جدید)؛
  تغییرِ حداقلی در `agent.go` (`reservedEnv`، `finish` برای containerهای role، `removeData` برای journal)، `tick.go` (گذر، `usage` بدونِ role/job، Heartbeat.Jobs، `Upgrade` در statusOf)،
  `reconfigure.go` (چکِ `upgrade_in_progress`)، `config.go`/`cmd/agentd/config.go` (`UPGRADE_*`, `JOB_*`، اختیاری SIGHUP برای allowlist)، `errors.go`، `cmd/agentd/serve.go` (دو registration).
- `DESIGN.md §۱۴` ← اشاره به این سند؛ `README.md` جدول فرمان‌ها و envها؛ `CHANGELOG`.
- **تست‌ها:** همهٔ unit/Docker از §۱۲ برای agentmanager. **done-when:** `go vet ./... && go test -race -count=1 ./...` و `AGENT_TEST_DOCKER=1 …`.

### بستهٔ ۲ — creator (مالک: `creator/**`)
- `migrations/0017_upgrades.sql` + گسترشِ `invariants_test.sql`.
- `internal/rollout` (جدید: ماشینِ حالت‌ها، runner، eligibility، ترتیب نسخه، `rollback_floor`)، `internal/store/rollouts.go` (جدید) و تغییرِ `store/console.go` `Renew` (حذفِ بروزرسانیِ `instances.version_id` + ساختِ آیتم)،
  `store/fleet.go` (`ReportUpgrade`, jobs)، `internal/fleet` (`Heartbeat` ← upgrade/jobs)، `internal/agentclient` (`Upgrade`, `Job`)،
  `internal/api/rollouts.go` (۱۰ handler) + `view.go` (`PrevVersion`, `Upgrade`)، `internal/notify/upgrades.go` (sweeper) و `cmd/creatord` (ثبتِ subjectها، loop، `notices.go`).
- `README.md`/`REVIEW.md §3.9` ← بسته‌شده؛ `CHANGELOG`.
- **تست‌ها:** بخشِ creator از §۱۲. **done-when:** `go vet ./... && go test -race -count=1 ./...` + SQL با Postgres واقعی.

### بستهٔ ۳ — runnerِ migration و convention در uploader (مالک: `products/uploader/migrations/embed.go`, `products/uploader/internal/migrate/**`, `cmd/uploaderd/migrate.go`، سندها)
- ⚠️ `products/uploader` git محلی دارد و **کارِ نیمه‌تمامِ لین‌های دیگر** در working tree است: این بسته فقط فایل‌های جدید می‌سازد و **commit نمی‌کند**.
- `migrations/embed.go` (`package migrations`، `//go:embed 0*.sql`)، `internal/migrate` (runner: lock، `schema_migrations`، checksum، baseline، `no-transaction`، lint)،
  `cmd/uploaderd`: اگر `productv1.IsMigrate(os.Args[1:])` پیش از `FromEnv` به runner برود (`migrate` و `migrate baseline --through`)؛ خروجی با exit codeهای §۴.۶.
- `docs/` ← «چطور یک migration expand-only بنویسیم» (این سند §۴.۲ را ارجاع می‌دهد) و checklistِ سازگاریِ Redis/NATS.
- **تست‌ها:** بخشِ uploader از §۱۲؛ `run_isolation.sh` باید سبز بماند. **done-when:** `go vet ./... && go test -count=1 ./internal/migrate/...` + تستِ Postgres واقعی.

### بستهٔ ۴ — صفحهٔ panel (مالک: `panel/**`)
- `internal/console`: متدهای جدید (`Versions`, `Rollouts`, `Rollout`, `StartRollout`, `Pause/Resume/Abort`, `UpgradeInstance`, `RollbackInstance`, `PrepareVersion`) روی `creatorv1`،
  `internal/hub/versions.go` + مسیرها و تست، `web/src/pages/admin/Versions.tsx` + i18n (فارسی/انگلیسی، متنِ «نسخه‌ها و به‌روزرسانی»)، لینک در Shell،
  و نمایشِ نسخه/«به‌روزرسانی در انتظار» در `Bot.tsx`. طبقِ حافظه: برای UI از اسکیل `ui-ux-pro-max` و harnessِ اسکرین‌شات استفاده شود، hub بعد از هر build وب دوباره deploy شود.
- **تست‌ها:** hub (کلمپ، authz، 400) + اسکرین‌شات. **done-when:** `go vet ./... && go test -count=1 ./...` و `npm run build`.

### بستهٔ ۵ — ترتیبی، پس از ۱ تا ۴ (مالک: `devstack/**`)
- `devstack/cmd/brokenprobe`، `scripts/up.sh` (build imageهای نسخهٔ ۲/۳/خراب، `uploader.migrate.env` با DSNِ مالک و ساختِ نقشِ `uploader_owner` login، رفتن از `psql` migration به job برای uploader،
  baseline)، `cmd/e2e` مراحلِ جدید، `scripts/e2e-upgrade.sh`.
- سپس upgradeِ زندهٔ رباتِ تست: ساختِ نسخهٔ ۲، prepare، rolloutِ تک‌instance، تأییدِ پاسخ‌دهی و نسخه، سپس همان با imageِ خراب و مشاهدهٔ rollback.
- **done-when:** `scripts/e2e-upgrade.sh` سبز + خروجیِ `docker ps` و لاگ‌ها ضمیمهٔ گزارش.

**ترتیب:** ۱–۴ موازی؛ ۱ و ۲ از همان قرارداد استفاده می‌کنند و یکدیگر را در تست با ساختگی می‌بینند (agentclient در creator با fake agent؛ agent با creator فرضی). ۵ پس از ادغام.

---

## ۱۴. تصمیم‌هایی که در این طرح گرفته شد و در فهرستِ شما نبود

1. **journal تک‌فایل که همان گزارش هم هست** (§۲.۳) و بازیابیِ مبتنی بر واقعیت، نه ماشینِ حالتِ خالص.
2. **`Runtime.Rename`** و containerِ `-prev` / `-failed`؛ `-failed` برای دیدنِ لاگ نگه داشته می‌شود.
3. **env بازسازی‌شده از فایل‌های سرور** (نه از `Inspect`) با حفظِ متغیرهای instance (§۲.۴ گام ۸).
4. **گزارشِ level در heartbeat** (بدونِ eventِ جداگانه)، `Observed=provisioning` در حینِ upgrade.
5. **`job` به‌ازای (نسخه، سرور)**، idempotent با advisory lock؛ فایلِ جداگانهٔ `<product>.migrate.env` برای DSNِ مالک؛ `PRODUCT_MIGRATE_DSN` رزروشده.
6. **حالتِ `skipped` برای آیتم** و حالتِ `stopped` برای rollout (به‌علاوهٔ فهرستِ شما).
7. **suspended همیشه skip؛ grace با `include_grace`** (پیش‌فرض: بله در panel) — §۵.۶.
8. **تمدید فقط `subscriptions.version_id` را می‌برد؛ `instances.version_id` را فقط upgrade** (اصلاحِ باگِ موجود) و `EnqueueCatchUp` هنگام resume.
9. **ترتیبِ نسخه = ترتیبِ ثبت** (`created_at`)، `rollback_floor` برای contract، `allow_downgrade` صریح.
10. **یک rolloutِ fleet باز به‌ازای محصول**؛ single/renewal/rollback هم‌زمان مجازند.
11. **`admin.version.prepare`** (اجرای migration پیش از rollout) و `version_migrations`.
12. **قاعدهٔ `/healthz`**: ۲۰۰ فقط پس از پایان startup؛ و لینترِ expand-only در runner.
13. **اجازهٔ upgrade برای instanceِ `failed`/crash-loop** (تعمیر)؛ rollbackِ آن فقط اطلاعاتی است.
14. **notice** در جدولِ جدا (`upgrade_notices`) با همان الگوی claim، نه افزودن به `instance_notices` (PK و CHECK آن به expiry گره خورده).

## ۱۵. جاهایی که فکر می‌کنم تصمیمِ قبلی غلط یا ناقص است

- **«نگه‌داشتنِ containerِ قبلی»** درست است و آن را حفظ کردم، ولی بدون دو چیز ناکافی است: (الف) یک journalِ پایدار (چون Docker حالتِ «در میانهٔ upgrade» ندارد)،
  (ب) نام: چون `LocalName` ثابت است باید old با rename کنار برود. هزینهٔ آن: `Runtime.Rename` و چند استثنا در Tick.
- **«instance.version فقط با موفقیت»** با کدِ فعلی ناسازگار است (`store.Renew`)؛ بدون اصلاحِ آن، تصمیم ۴ عملاً اجرا نمی‌شود. اصلاح در بستهٔ ۲ است و رفتارِ مرئی را
  عوض می‌کند: بعد از تمدید تا ≈ ۱۰–۳۰ ثانیه `Version≠PlanVersion` است.
- **«migration را مرحلهٔ creator یا job»**: job را انتخاب کردم؛ ولی «پیش از rollout» کافی نیست: **خریدِ تازه** نیز با نسخهٔ جدیدِ پلن provision می‌شود. اگر نسخه‌ای
  با migration به پلن وصل شود پیش از prepare، خریدِ تازه روی schemaی قدیمی می‌رود. توصیه: وصل‌کردنِ پلن به نسخه (و `released=true`) برای محصولِ `migrates` منوط به
  `version_migrations` موفق روی سرورهای عضو (چکِ ساده در `catalog`/API). این در بستهٔ ۲ آمده ولی رفتارِ جدید است و باید تأیید شود.
- **دروازهٔ ۱۵ ثانیه‌ای فقط `/healthz` را می‌بیند**: باگی که بعد از ۱۵ ثانیه ظاهر شود (یا فقط در یک مسیرِ ربات) را نمی‌گیرد. بهترین دفاع، `pause-on-first-failure` +
  batch=۱ برای نسخه‌های پرریسک و `Behind` در پنل است؛ canary واقعی (پیامِ آزمایشیِ ربات) در این نسخه نیست.
- **ترتیب بر اساس `created_at`** برای backport ضعیف است؛ semverِ اجباری در `product_versions.version` بهتر است ولی رکوردهای موجود را لمس می‌کند — برای نسخهٔ بعد.
- **`ALLOWED_IMAGES` ثابت و نیازمندِ restart** هر بار که نسخه‌ای می‌آید؛ پیشنهاد SIGHUP/فایل (بستهٔ ۱، اختیاری).
- **تمدید اگر upgrade را شکست بدهد** مشتری را بی‌خبر می‌گذارد (نه notice، نه خطا). عمداً چنین گفتید؛ فقط توجه که `PlanVersion≠Version` در UI مشتری ممکن است
  بی‌توضیح بماند؛ متنِ پیشنهادی: «به‌روزرسانی به‌زودی اعمال می‌شود» (نه «انجام شد»).

---

## ۱۶. پیاده‌سازی بستهٔ ۱ (agentmanager) — آنچه ساخته شد و انحراف‌ها

**ساخته‌شده:** `Runtime.Rename`؛ `Spec.{Cmd,OneShot,NoData}`؛ کلاینت Docker (`rename`، `RestartPolicy no`، `Cmd`، بدونِ bind)؛
fake با fault-injection (`CrashBefore(n)` / `CrashAfter(n)` / `Revive`، `AfterOp`، `BeforeStart`)؛ `internal/agent/{upgrade,upgrade_journal,job}.go`؛
`InstanceStatus.Upgrade` و `Heartbeat.Jobs`؛ ثبتِ `upgrade` و `job` در `serve.go`؛ `UPGRADE_*`، `JOB_RETENTION`، `ALLOWED_IMAGES_FILE` + SIGHUP.

**انحراف‌ها از متنِ بالا (هر کدام با دلیل):**

1. **نقشِ `-prev`/`-failed` از نامِ container خوانده می‌شود، نه برچسبِ `platform.role`.** Docker برچسبِ containerِ ساخته‌شده را عوض نمی‌کند ولی rename را می‌کند؛
   پس containerِ قدیمی که به `-prev` می‌رود نمی‌تواند `role=previous` بگیرد. `roleOf` نام را با `LocalName(instance)+"-prev|-failed"` تطبیق می‌دهد.
2. **reload با SIGHUP از `ALLOWED_IMAGES_FILE` می‌خواند.** env یک پراسسِ زنده عوض نمی‌شود، پس «ALLOWED_IMAGES را دوباره بخوان» معنایی ندارد. فایل (هر خط یا کاما یک مرجع، `#` توضیح)
   باید زیرِ `ENV_DIR` باشد (پوشه mount شده است، نه تک‌فایل، تا تغییر دیده شود). فهرستِ مؤثر = `ALLOWED_IMAGES` ∪ فایل. فایلِ مفقود/بدشکل در startup خطاست و روی SIGHUP لاگ می‌شود و فهرستِ قبلی می‌ماند.
   restart مثلِ قبل کار می‌کند.
3. **لغوِ context و «engine در دسترس نیست» هر دو یعنی «همین‌جا بایست، journal را دست نزن».** یک `Stop`/`Create` که چون agentd بسته می‌شود لغو شد خطای `context canceled` می‌دهد (روی Dockerِ واقعی دیده شد)؛
   اگر آن را شکستِ create حساب کنیم یک ارتقای سالم به rollback می‌رود. فقط شکست‌های واقعیِ engine (غیرِ این دو) `start_failed`/`stop_failed` می‌شوند.
4. **دروازه وقتی `HEALTH_PROBE=false`:** probe نمی‌شود؛ «running بودنِ بی‌restart و بی‌OOM به‌مدتِ `UPGRADE_STABLE`» کافی است (محیطِ توسعه).
5. **دلیلِ شکستِ دروازه از آخرین exit code:** `on-failure` هر exit غیرصفر را (۷۸ و ۶۹ هم) restart می‌کند؛ `RestartCount` تغییر کرده ولی `State.ExitCode` هنوز آخرین اجراست، پس ۷۸ ← `config_invalid` حتی بعد از restartِ engine.
6. **timeout در job بدونِ حافظه:** هر خروجِ غیرصفر که `FinishedAt−StartedAt ≥ timeout` باشد `timeout` است (agent در همان مرز kill می‌کند؛ کدی که پراسس هنگامِ kill می‌دهد متفاوت است: ۱۳۷، ۱۴۳ یا ۲).
   ۱۳۷/۱۴۳ بدونِ timeout و OOM ← `killed`؛ ۷۸ ← `config_invalid`؛ ۷۵ ← `locked`؛ بقیه ← `migrate_failed`.
7. **شکستِ create/start یک job فقط در حافظه می‌ماند** (`jobFails`، تا `JOB_RETENTION`): containerی نیست که ثبتش کند و ADR فایلِ job نمی‌خواهد. با restartِ agent گم می‌شود؛ creator با کلیدِ جدید دوباره می‌فرستد.
8. **resume با Tick و بدونِ backoffِ جدا:** هر `TICK_EVERY` یک goroutine برای journalِ بازِ بدونِ goroutineِ زنده شروع می‌شود؛ خطای موقتِ engine فقط همان goroutine را تمام می‌کند.
9. **اگر هیچ‌کدام از دو container (قدیمی/جدید) نبود** (پیش از stop یا پس از آن) ← `done(failed, previous_lost)`.
10. **pass اضافه‌شده:** `upgradePass` برای journalِ `done(succeeded)` که `-prev`اش حذف نشده، آن را (stop‌شده است) پاک می‌کند.

**نبوده/تأییدنشده:** E2E روی devstack با imageِ خراب و `kill -9` روی agentِ واقعیِ compose (بستهٔ ۵). تست‌های Dockerِ واقعی با imageهای محلیِ `docker import` (`internal/agent/testdata/probe`) اجرا شدند، نه با proxyِ سوکت:
`CONTAINERS=1 POST=1` در proxy برای `rename` لازم است و در این بسته آزمایش نشد.

**E2E روی devstack (بستهٔ ۵، ۲۰۲۶-۱۱-۱۵):** `devstack/scripts/e2e-upgrade.sh` با creator و agentd واقعی، Docker واقعی و `docker-socket-proxy` اجرا شد:
(a) ارتقا با migration واقعی (`uploaderd migrate` به‌صورت job، یک‌بار، داده و `-prev` درست)، (e) rollback دستی، (b) سه imageِ خراب ← `rolled_back` با دلیل‌های
`config_invalid`/`unhealthy`/`crash_loop`، همان containerِ قدیمی دوباره بالا، `-failed` متوقف، rollout با اولین شکست paused، (c) `docker kill` روی agentd در پنجرهٔ سلامت ← ارتقا تمام
شد و هرگز دو container هم‌زمان نبود، (f) migrationِ شکست‌خورده ← containerها دست‌نخورده، paused، پس از رفعِ علت و prepare دوباره و resume ادامه یافت، (g) `rename` از راهِ proxy با
`CONTAINERS=1 POST=1` کار می‌کند (۲۰۴) و `/exec/*/start` و `/info` ۴۰۳ می‌گیرند. تغییر در compose لازم نبود. باگ‌های پیداشده: (۱) `uploaderd migrate baseline --through 0014` عددِ `0014`
را octal می‌خواند (=۱۲) و دو فایل را ثبت نمی‌کرد؛ (۲) `Job` وقتی `Create` با `context deadline exceeded` تمام می‌شد `start_failed` ثبت می‌کرد در حالی که container ساخته شده و موفق اجرا شده
بود ← حالا خطای context «دوباره بفرست» است نه حکم (تست `TestJobCreateTimeoutIsNotAFailure`). کلیدِ فرمان `up:<item>` است (نه `up:<item>:<attempt>`)؛ تلاشِ دوباره بعد از rollback یک item و
کلیدِ تازه دارد و ارسالِ مجدد همان item با همان کلید `Duplicate` می‌گیرد؛ کامنتِ قراردادها اصلاح شد.
