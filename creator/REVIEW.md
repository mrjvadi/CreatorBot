# بازبینیِ creator — ۲۰۲۶/۰۹/۲۱

خواندنِ انتقادیِ کلِ ماژول، بعد از اینکه `store`، `payclient` و `saga` نشستند.
هدف: چه چیزی واقعاً درست است، چه چیزی غلط است، چه چیزی هنوز نیست.

---

## ۱. دو باگ که پیدا و رفع شدند

هر دو با یک تست ثابت شدند، بعد رفع شدند، و تست ماند.

### ۱.۱ `store.Lapsed` لغو را با انقضا یکی می‌گرفت

```sql
where grace_until < $1 or cancelled_at is not null   -- قبل
where grace_until < $1                                -- بعد
```

دامنه (`subscription.StateAt`) درست بود: لغو یعنی «تمدید نکن»، نه «الان خاموش
کن». کسی که وسطِ دوره لغو می‌کند، تا آخرِ چیزی که پولش را داده سرویس دارد. ولی
کوئریِ store هر اشتراکِ لغوشده را lapsed برمی‌گرداند — و reconcilerی که روی آن
ساخته می‌شد، همان لحظه‌ای که مشتری دکمهٔ لغو را می‌زد instanceِ پرداخت‌شده‌اش را
پاک می‌کرد.

**درسش:** دامنه و store دو بار یک قاعده را می‌گفتند و هیچ تستی آن دو را با هم
نمی‌سنجید. `TestACancelledSubscriptionStillInItsTermIsNotLapsed` حالا این کار
را می‌کند.

### ۱.۲ خریدِ در حالِ provisioning جایی روی سرور نمی‌گرفت

ردیفِ `instances` فقط موقعِ completion نوشته می‌شود. بینِ «به سرور گفتیم
container بساز» و «جوابش آمد»، سرور دارد کار می‌کند ولی `Servers()` صفر
می‌شمرد. نتیجه: placement برای یک burst از خرید مدام همان ماشین را انتخاب
می‌کرد، همه روی یک سرور می‌رفتند، و یک دقیقه بعد همه با هم شکست می‌خوردند.

رفع: `Servers()` و `fleet_utilisation()` (در `0003_pending_slots.sql`) هر دو
خریدهای `provisioning` روی هر سرور را هم می‌شمرند.

---

## ۲. چه چیزی واقعاً محکم است

کوتاه، چون اینجا جایی نیست که وقت بگذارید:

- **مسیرِ پول.** hold → capture/release با کلیدهای مشتق‌شده، تراکنشِ completion،
  guarded update. تست‌ها crash بینِ capture و write، دو runnerِ هم‌زمان، و
  hold ای که قبلاً capture شده را می‌پوشانند. این بخش را می‌شود به آن تکیه کرد.
- **ثابت‌های اسکیما.** ۲۰ نوع نوشتنِ غلط در خودِ Postgres رد می‌شوند.
- **مرزها.** `purchase.Wallet` و `purchase.Provisioner` را مصرف‌کننده اعلام
  کرده؛ هیچ ماژولی ماژولِ دیگر را import نمی‌کند.
- **یک ساعت برای هر timeline.** بعد از باگِ جلسهٔ قبل، خرید فقط با ساعتِ
  دیتابیس زمان‌بندی می‌شود.

---

## ۳. آنچه غلط یا ناتمام است — به ترتیبِ اهمیت

### ۳.۱ تمدید هیچ مسیرِ پولی ندارد ⚠️ بزرگ‌ترین حفره

`subscription.Renew` خالص است و `store.DueForRenewal` می‌گوید چه کسی موعدش
رسیده. ولی هیچ‌چیز **پول نمی‌گیرد**. پلن‌های مدت‌دار با تمدید تصمیمِ قفل‌شده
بود، و الان یک اشتراک بعد از ۳۰ روز + grace فقط تمام می‌شود.

تمدید یک پرداخت است و همان انضباطِ خرید را می‌خواهد:

- کلیدِ مشتق‌شده: `renew:<subscription>:<renewals+1>`. شمارندهٔ `Renewals`
  دقیقاً برای همین وجود دارد — تلاشِ دوم برای تمدیدِ شمارهٔ ۳ همان کلید را
  می‌سازد و ولت replay می‌کند.
- ترتیب: **اول pay، بعد extend.** برعکسش یعنی مشتری زمان گرفته و پولش نرفته.
  اگر pay موفق و extend ناموفق، sweep بعدی با همان کلید دوباره می‌آید، ولت
  replay می‌کند، extend انجام می‌شود.
- شکستِ pay (موجودی) خطا نیست — grace همین‌جا معنی پیدا می‌کند.

### ۳.۲ `observed_at` دوباره دو ساعت را قاطی می‌کند

در `saga.complete`:

```go
inst.Report(instance.ObservedRunning, "", now)   // now = ساعتِ runner
```

بعد گزارش‌های واقعی از agentmanager با ساعتِ **او** می‌آیند، و `store.Report`
هر گزارشی را که `observed_at` اش قبل از مقدارِ ذخیره‌شده باشد **می‌اندازد**.
اگر ساعتِ runner جلوتر از agentmanager باشد، اولین گزارش‌های واقعیِ بعد از
completion همه دور ریخته می‌شوند تا زمانِ agentmanager به مهرِ runner برسد.

همان باگی که برای `updated_at` رفع شد، اینجا در جای دیگری زنده است.

رفع: `Provisioner.Status` باید زمانِ مشاهده را هم برگرداند (از ساعتِ
agentmanager)، و `complete` همان را بنویسد. همهٔ `observed_at`ها از یک ساعت:
ساعتِ کسی که مشاهده کرده.

**رفع شد.** `purchase.Status` حالا `ObservedAt` دارد (از `reply.ObservedAt`ِ
agentmanager در `agentclient.Status`) و `saga.complete` همان را می‌نویسد؛ فقط اگر
صفر باشد به ساعتِ creator برمی‌گردد. مسیرِ تمدید `observed_at` نمی‌نویسد، پس
مشکلی ندارد. تست: `TestCompleteStampsTheAgentsClockNotCreators` (گزارشِ بعدیِ
agent با وجودِ جلوتر بودنِ ساعتِ creator پذیرفته می‌شود).

### ۳.۳ reconciler وجود ندارد

`store.Unhealthy`، `instance.Health`، `instance.DesiredFor` همه هستند و
هیچ‌چیز اجرایشان نمی‌کند. و هیچ مصرف‌کننده‌ای برای هارت‌بیتِ agentmanager
(`agent.<server_id>.heartbeat`) نیست که `store.Report` و `SaveServer.LastSeen`
را تغذیه کند. بدونِ آن، `LastSeen` هیچ‌وقت به‌روز نمی‌شود و placement بعد از
`MaxSilence` هیچ سروری را نمی‌بیند.

نکته برای وقتی نوشته می‌شود: `LastSeen` باید با ساعتِ **creator** (لحظهٔ
دریافت) مهر بخورد، چون placement آن را با `now()`ِ creator مقایسه می‌کند.
`observed_at` برعکس با ساعتِ agentmanager (۳.۲). دو ستون، دو ساعت، هرکدام
درست — ولی باید صریح باشد.

### ۳.۴ `DesiredStopped` کدِ مرده است، و پرشِ grace→removed تند است

`instance.DesiredFor` فقط `Running` یا `Removed` برمی‌گرداند؛ شاخهٔ
`Stopped` هرگز اجرا نمی‌شود. و `Removed` **نهایی** است (`Want` احیا را رد
می‌کند). یعنی یک ساعت بعد از پایانِ grace، instance حذف‌شده اعلام می‌شود و
داده‌اش رفتنی است. مشتری‌ای که یک روز دیر تمدید کند، instanceِ نو با دادهٔ
خالی می‌گیرد.

این یک تصمیمِ محصول است، نه باگ — ولی الان تصادفی گرفته شده. دو گزینه:
grace → **stopped** (داده می‌ماند، مثلاً ۷ روز) → removed؛ یا همین که هست،
ولی آگاهانه و در سند.

### ۳.۵ placement نمی‌داند image روی کدام سرور هست

سندِ agentmanager: whitelistِ `ALLOWED_IMAGES` و **هیچ‌وقت pull نمی‌کند** —
image باید از قبل روی سرور باشد. ولی `placement.Choose` فقط ظرفیت و region و
حافظه را می‌بیند. می‌تواند سروری را انتخاب کند که image را ندارد، و deploy
آنجا قطعاً شکست می‌خورد — بعد از اینکه hold گرفته و purchase در provisioning
نشسته.

هارت‌بیتِ agentmanager فهرستِ containerها را دارد؛ فهرستِ imageها را هم باید
داشته باشد، و `placement.Server` یک `Images []string` بگیرد که `Choose` بر
اساسِ `ArtifactRef` فیلتر کند.

**رفع شد.** مایگریشنِ `0005_server_images.sql` ستونِ `servers.images` را اضافه کرد؛
`fleet.Heartbeat` فهرست را ذخیره می‌کند، `placement.Server.Images` و
`Requirements.ArtifactRef` هست و `Choose` سرورِ بدونِ image را با دلیلِ
`does not hold image` رد می‌کند؛ saga همیشه `offer.Version.ArtifactRef` را می‌فرستد.
تست: `TestAServerWithoutTheImageIsNotChosen`، `TestAHeartbeatsImagesEndUpOnTheServerRow`،
`TestAServersImagesRoundTrip`.

### ۳.۶ نیازمندی‌های placement سراسری‌اند، نه per-product

`saga.Config.Region` و `MemoryMB` برای **همهٔ** خریدها یکی است. ولی یک
game server و یک رباتِ آپلودر حافظهٔ متفاوتی می‌خواهند. این باید روی
`ProductVersion` (یا `Plan`) باشد و از `Offer` بیاید.

**رفع شد.** مایگریشنِ `0006_placement_needs.sql`: `product_versions.memory_mb` (حافظه
مالِ build است) و `plans.region` (محلِ اجرا تصمیمِ تجاری است). مقدارِ خالی/صفر یعنی
پیش‌فرضِ سرویس (`PLACEMENT_REGION` / `PLACEMENT_MEMORY_MB` می‌مانند). همان حافظهٔ مؤثر به
درخواستِ provision هم می‌رود (`MemoryMB` در `purchase.ProvisionRequest` → agentclient).
تست: `TestAVersionsMemoryOverridesTheConfigDefault`، `TestAPlansRegionOverridesTheConfigDefault`،
`TestAVersionsMemoryAndAPlansRegionRoundTrip`.

### ۳.۷ کلاینتِ agentmanager: شکلش با فرضِ `Provisioner` نمی‌خواند

حالا که سندش را دارم:

| فرضِ `purchase.Provisioner` | واقعیتِ agentmanager |
|---|---|
| `Status` یک request/reply | وضعیت فقط در هارت‌بیت می‌آید؛ request/reply نیست |
| `Provision(key, …)` idempotent روی key | `deploy.<server_id>` روی JetStream؛ سند چیزی از dedup نمی‌گوید |
| یک subject | per-server: `deploy.<server_id>`، و نتیجه روی `agent.<server_id>.result` |

پس `Status` باید از هارت‌بیت‌های مصرف‌شده ساخته شود (کلاینت state نگه
می‌دارد)، نه از یک درخواست. و idempotencyِ `Provision` باید صریح تأیید شود —
یا agentmanager روی یک شناسه dedup می‌کند، یا با `Nats-Msg-Id` روی JetStream.
**تا تأیید نشده، فرضِ «فرستادنِ دوباره امن است» در `saga.ask` فرض است، نه
تضمین.** این تنها جایی در saga است که امنیتِ retry به رفتارِ سرویسِ دیگری
تکیه دارد که ما ننوشته‌ایم.

### ۳.۸ creator هیچ APIی ندارد

هیچ‌چیز `store.Begin` را صدا نمی‌زند. `svc.v1.creator.*` وجود ندارد. و وقتی
نوشته شود، سؤالِ مهمش auth است: ربات می‌گوید «کاربر ۱۲۳۴۵ می‌خواهد بخرد» و
creator باید حرفِ ربات را باور کند. یعنی خریدار را **caller** تعیین می‌کند،
و caller باید یک سرویسِ معتبر باشد (`bot_` validation از `auth`) — وگرنه هر
کسی روی NATS می‌تواند برای هر کسی hold باز کند.

### ۳.۹ سه تصمیمِ کوچک‌تر که الان تصادفی‌اند

- **پلنِ archive‌شده تا ابد تمدید می‌شود** — `Renew` فقط `Renewable` را چک
  می‌کند نه `Archived`. شاید عمدی است (grandfathering)، ولی باید نوشته شود.
- ~~**مسیری برای ارتقای نسخه نیست.**~~ **رفع شد (۲۰۲۶/۱۱/۱۰، ADR-002، migration `0017`).**
  بدترش این بود که `store.Renew` همان لحظهٔ تمدید `instances.version_id` را عوض
  می‌کرد بدونِ هیچ redeploy: «تمدید ربات را به نسخهٔ X می‌برد» یک وعدهٔ دروغ بود و
  creator نسخه‌ای را «اجراشده» می‌گفت که container‌اش آن نبود. حالا
  `subscriptions.version_id` = نسخه‌ای که مشتری **مستحق** است (تمدید می‌برد‌ش) و
  `instances.version_id` = نسخه‌ای که **اجراست** (فقط موفقیتِ upgrade عوضش می‌کند،
  `store.FinishItem`). تمدید در همان تراکنش یک rolloutِ `renewal` با یک آیتم می‌سازد [**منسوخ، ۲۰۲۶/۱۱/۱۵:** از `0018` تمدید نسخه را عوض نمی‌کند، رجوع `agentmanager/UPGRADE-CHOICE.md` R3] و
  `internal/rollout` آن را با فرمانِ `upgrade` به agent می‌رساند؛ شکستِ آن ربات را
  روی نسخهٔ قبلیِ سالم می‌گذارد و در `Instance.Upgrade` دیده می‌شود. جزئیات:
  README «ارتقای نسخه» و `agentmanager/UPGRADE.md`.
- **پلن با داراییِ غیرفعال** (مثلاً CREDIT) → ولت `asset_disabled` می‌دهد →
  `payclient` نگاشتش نمی‌کند → saga پانزده دقیقه retry می‌کند و بعد «gave up»
  می‌گوید. خریدار باید همان لحظه بشنود «این پلن الان قابلِ خرید نیست».
- **حسابِ درآمد** در creator (`Revenue`) و ولت (`REVENUE_ACCOUNT`) دو config
  جدا هستند که باید با هم بخوانند و هیچ‌جا ثبت نشده.

---

## ۴. ترتیبِ پیشنهادی

۱. **۳.۲** — یک تغییرِ کوچک در `Provisioner.Status`، قبل از اینکه کلاینت
   نوشته شود و شکل قفل شود.
۲. **۳.۷ + ۳.۳** — کلاینتِ agentmanager روی subjectهای واقعی، با مصرف‌کنندهٔ
   هارت‌بیت. این reconciler را هم می‌سازد.
۳. **۳.۵ + ۳.۶** — placement با image و نیازمندیِ per-version. کوچک، ولی
   بدونش اولین deployِ واقعی می‌تواند به سرورِ اشتباه برود.
۴. **۳.۱** — runnerِ تمدید. بعد از ۱ و ۲، چون به همان زیرساخت تکیه دارد.
۵. **۳.۸** — API و auth. آخر، چون تا اینجا هیچ‌چیز قابلِ صدازدن نبود.
۶. **۳.۴ و ۳.۹** — تصمیم‌های محصول؛ یک جمله هرکدام، هر وقت.

---

## ۵. دامنه‌ها (۲۰۲۶/۱۰/۳۱)

چیزهایی که هنگامِ ساختِ `instance_domains` پیدا شد و هنوز تصمیمِ صریح یا کار می‌خواهند:

- **(۲۰۲۶/۱۰/۳۱، تصمیمِ مالک) آدرسِ اصلی را مالک انتخاب می‌کند.** دیگر دامنهٔ تازه‌فعال
  خودکار canonical نمی‌شود؛ `domain.main` + ستونِ `preferred` (migration `0008`).
  canonical = hostِ preferred تا وقتی `active` است، وگرنه پیش‌فرض؛ هر تغییرِ واقعی یک
  reconfigure. سقفِ دامنه هم به‌ازای پلن است (`plans.max_domains`، `NULL` = env). پایین‌آوردنِ
  سقف دامنه‌های موجود را حذف نمی‌کند، فقط افزودنِ جدید را می‌بندد. بندهای پایین که
  می‌گویند «canonical همان دامنهٔ مشتری می‌شود» با این تصمیم منسوخ‌اند.
- **instanceهای قبل از این قابلیت زیردامنهٔ پیش‌فرض ندارند.** slug در لحظهٔ خرید از
  `DOMAIN_SALT` و شناسهٔ خرید مشتق می‌شود و برای خریدهای قدیمی هیچ‌وقت ثبت نشد.
  `domain.add` روی آن‌ها کار می‌کند (canonical فقط اگر مالک با `domain.main` انتخابش کند همان دامنهٔ مشتری می‌شود و با حذفش
  `PublicURL` خالی)، ولی `edge.allow` برایشان زیردامنه‌ای ندارد. اگر لازم شد، یک
  backfill با slugِ تصادفیِ ماندگار (نه مشتق) و یک `reconfigure` کافی است.
- **`DOMAIN_SALT` را نمی‌شود عوض کرد.** slug یک‌بار موقعِ provision و یک‌بار موقعِ completion
  از روی salt ساخته می‌شود؛ salt عوض‌شده در میانهٔ یک خریدِ ناتمام، `PublicURL` ارسالی را
  با ردیفِ ثبت‌شده ناهماهنگ می‌کند. (برخوردِ slug در عمل ممکن نیست: ۵۰ بیت؛ ولی اگر
  رخ دهد completion همیشه شکست می‌خورد و خرید با `STUCK_AFTER` برگشت می‌خورد.)
- **جابه‌جاییِ canonical یعنی restartِ container.** DNSِ ناپایدار می‌تواند هر
  `DOMAIN_PENDING_RECHECK` یک بار ربات را راه‌اندازی مجدد کند؛ اگر دیده شد، باید
  یک هیسترزیس (مثلاً دو سنجشِ ناموفقِ پیاپی پیش از dangling) اضافه شود.
- **`migrations/invariants_test.sql` از قبل شکسته بود** (بلوکِ «what must still succeed»
  `server_id` را برای purchaseِ provisioning نمی‌گذاشت و روی ۰۰۰۲+ شکست می‌خورد)؛ همان
  یک خط اصلاح شد و ثابت‌های ۰۰۰۷ به آن اضافه شد.
