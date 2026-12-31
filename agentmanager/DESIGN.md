# agentmanager — طراحی (ADR-001)

**وضعیت:** پذیرفته‌شده · ۲۰۲۶-۱۰-۳۰
**جای خالی‌ای که پر می‌کند:** `creator/README.md` — «خودِ agentmanager (سمتِ سرور) ⬜»

agentmanager روی هر سرور اجرا می‌شود و تنها کارش این است که containerِ محصول‌ها را
همان‌طور که creator خواسته بالا بیاورد، نگه دارد، گزارش بدهد و پاک کند. تصمیم
نمی‌گیرد چه چیزی باید اجرا شود (CB-03)؛ فقط اجرا می‌کند و می‌گوید چه می‌بیند.

قرارداد: `platform-contracts/agent/v1` (فرمان‌ها و heartbeat) و
`platform-contracts/product/v1` (محیطِ هر container). این سند فقط چیزهایی را
تصمیم می‌گیرد که آن دو باز گذاشته‌اند.

---

## ۱. حرف‌زدن با Docker: کلاینتِ دست‌نویسِ Engine API

**تصمیم:** یک کلاینتِ کوچکِ HTTP روی Docker Engine API، نسخهٔ ثابتِ `v1.44`،
بدونِ SDK.

- ماژولِ `github.com/docker/docker` از Docker v29 منسوخ شده و جایش
  `github.com/moby/moby/client` با API و نام‌های تازه آمده
  ([moby/client README](https://github.com/moby/moby/blob/master/client/README.md)،
  [pkg.go.dev](https://pkg.go.dev/github.com/moby/moby/client)). ما فقط هفت
  endpoint لازم داریم؛ وابستگی به کتابخانه‌ای که همین الان در حالِ جابه‌جایی است
  ارزشش را ندارد. همان دلیلی که آپلودر کلاینتِ Bot API را دست‌نویس کرد.
- `v1.44` روی Docker ۲۵ به بعد هست؛ ماشینِ توسعه `1.40..1.54` را می‌پذیرد.
- `POST /containers/create` **هرگز pull نمی‌کند** (pull کارِ CLI است، نه API).
  ما containerِ را با **شناسهٔ محلیِ image** می‌سازیم، نه با نام؛ پس حتی اگر
  روزی کسی proxy را باز کند، create روی imageی که نیست شکست می‌خورد.
- endpointها: `containers/create`، `start`، `stop`، `DELETE containers/{id}`،
  `containers/{id}/json`، `containers/json?all=1&filters=label`، `images/json`.
- قابلِ تست: سرورِ ساختگی با `httptest` + یک تستِ واقعی روی Docker که فقط با
  `AGENT_TEST_DOCKER=1` اجرا می‌شود.

## ۲. سوکتِ Docker: proxy، و سخت‌گیری داخلِ کد

**تصمیم:** `DOCKER_HOST=tcp://docker-socket-proxy:2375` با
[tecnativa/docker-socket-proxy](https://github.com/Tecnativa/docker-socket-proxy)
و فقط `CONTAINERS=1 IMAGES=1 POST=1`؛ بقیه (`EXEC`، `BUILD`، `VOLUMES`،
`NETWORKS`، `SYSTEM`، `SWARM`، `PLUGINS`، `AUTH`، `SECRETS`) خاموش. همان چیدمانِ
agentmanagerِ قدیمی.

ولی proxy فقط method و path را می‌بیند، **نه بدنهٔ create را**: کسی که agent را
بگیرد هنوز می‌تواند `Privileged:true` بفرستد. پس:

- **HostConfig از یک قالبِ ثابت ساخته می‌شود و هیچ‌چیزِ امنیتی از درخواست
  نمی‌آید.** `memory_mb` تنها عددی است که از creator می‌آید، و آن هم با سقفِ
  `MAX_MEMORY_MB` بریده می‌شود. (agentِ قدیمی `cap_add` و rootfsِ نوشتنی را از
  پیامِ NATS می‌پذیرفت — `CHANGELOG.md` بخشِ «باقی‌مانده» — این اینجا تکرار
  نمی‌شود.)
- هر عملیاتِ مخرب (stop/remove) اول برچسبِ `platform.managed=true` را چک
  می‌کند. حملهٔ `{"type":"remove","container_id":"postgres"}`
  (`docs/security-audit-2026-07-02.md`) اینجا راهی ندارد.

## ۳. قالبِ container

از [OWASP Docker Security Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Docker_Security_Cheat_Sheet.html)،
[Docker resource constraints](https://docs.docker.com/engine/containers/resource_constraints/)،
[docker run reference](https://docs.docker.com/reference/cli/docker/container/run/)
و [json-file logging](https://docs.docker.com/engine/logging/drivers/json-file/):

| فیلد | مقدار | چرا |
|---|---|---|
| `Privileged` | false | همیشه |
| `CapDrop` | `ALL` | محصول هیچ capabilityای لازم ندارد |
| `SecurityOpt` | `no-new-privileges:true` | |
| `ReadonlyRootfs` | true | تنها جای نوشتنی `PRODUCT_DATA_DIR` و `/tmp` است |
| `Tmpfs` | `/tmp: rw,noexec,nosuid,size=64m` | |
| `User` | `PRODUCT_USER` (پیش‌فرض `65532:65532`) | distrolessِ nonroot؛ هیچ محصولی root اجرا نمی‌شود |
| `Memory` = `MemorySwap` | `memory_mb` یا `DEFAULT_MEMORY_MB`، سقف `MAX_MEMORY_MB` | برابر بودن یعنی بدونِ swap؛ G-34 |
| `NanoCPUs` | `CPUS` (پیش‌فرض 1.0) | G-34 |
| `PidsLimit` | `PIDS_LIMIT` (پیش‌فرض 256) | fork bomb در همان container می‌ماند |
| `RestartPolicy` | `on-failure`، حداکثر `MAX_RESTARTS` (پیش‌فرض 5) | حلقهٔ crash محدود می‌ماند؛ بخشِ ۶ |
| `LogConfig` | `json-file`, `max-size=10m`, `max-file=3` | پیش‌فرضِ Docker بی‌سقف است |
| `Binds` | فقط `<DATA_ROOT>/<instance>:/data` | تنها mount؛ هیچ مسیرِ دیگری از host |
| `NetworkMode` | `PRODUCT_NETWORK` | hub و agent باید به پورت‌های داخلی برسند |
| پورتِ منتشرشده | هیچ | G-30 |
| `StopTimeout` | 20 ثانیه | `product/v1.StopGraceSeconds` |

## ۴. محیطِ container (product/v1)

به ترتیب، هر لایه روی قبلی:

1. `ENV_DIR/base.env` — آدرس‌ها و secretهای زیرساختِ همین سرور (`NATS_URL`،
   `REDIS_URL`، …). **روی NATS نمی‌آیند**؛ همان استدلالِ agentِ قدیمی.
2. `ENV_DIR/<product>.env` — مخصوصِ یک محصول (مثلاً `UPLOADER_POSTGRES_DSN`).
3. متغیرهای `product/v1` که agent خودش می‌سازد و **هیچ فایلی نمی‌تواند
   بازنویسی‌شان کند**: `PRODUCT_INSTANCE_ID`، `PRODUCT_ID`، `PRODUCT_VERSION`،
   `PRODUCT_OWNER`، `PRODUCT_SUBSCRIPTION`، `PRODUCT_DATA_DIR=/data`،
   `PRODUCT_HEALTH_ADDR=:8080`، `PRODUCT_ADMIN_ADDR=:8081`،
   `PRODUCT_PUBLIC_ADDR=:8082` (ثابت)، `PRODUCT_PUBLIC_URL` (فقط وقتی درخواست `public_url` دارد)، `PRODUCT_SETTINGS`،
   `PRODUCT_PLATFORM_SLOTS`، `PRODUCT_FREE`، و `PRODUCT_PLATFORM_KEY` از
   پیکربندیِ agent.

`settings` (که توکنِ ربات در آن است) به‌صورتِ env می‌رود. Docker secrets فقط در
swarm هست ([docs](https://docs.docker.com/engine/swarm/secrets/))؛ با Dockerِ
ساده env در `docker inspect` دیده می‌شود، ولی فقط برای کسی که به سوکت دسترسی دارد
— و سوکت پشتِ proxy و روی شبکهٔ خصوصی است. **ریسکِ پذیرفته‌شده، ثبت‌شده.**
راهِ بهتر (کپیِ فایل در tmpfs پیش از start) بعداً، وقتی محصول‌ها خواندن از فایل را
پشتیبانی کنند. settings و env هرگز لاگ نمی‌شوند (G-35).

## ۵. idempotency و حالت — بدونِ دیتابیس

**تصمیم:** خودِ Docker منبعِ حقیقت است؛ agent هیچ وضعیتِ پایداری در حافظه
نگه نمی‌دارد (G-21).

- نامِ container قطعی است: `inst-` + ۲۴ رقمِ hexِ `sha256(instance)` (نامِ محلی؛ پایین‌تر). Docker نامِ تکراری را با 409
  رد می‌کند، پس دو create هم‌زمان نمی‌توانند دو container بسازند.
- برچسب‌ها: `platform.managed=true`، `platform.instance`، `platform.provision_key`،
  `platform.artifact_ref`، `platform.owner`، `platform.product`،
  `platform.version`، `platform.subscription`.
- **provision تکراری:** اگر containerِ همین نامِ محلی با همان
  `provision_key` هست → `duplicate=true` و وضعیتِ فعلی؛ کاری تکرار نمی‌شود.
  با کلیدِ دیگر → `already_exists` (یک instance مالِ یک خرید است).
- **teardown:** یک «سنگِ قبر» در `DATA_ROOT/.tombstones/<نام محلی>` نوشته
  می‌شود، **قبل از** هر کاری. بعد stop (۲۰ ثانیه) و remove و پاک‌کردنِ دادهٔ
  instance در پس‌زمینه، چون stop از مهلتِ ۲۰ ثانیه‌ایِ handler بیشتر است. پاسخ
  `stopped` تا حذف تمام شود، بعد `gone`. teardown تکراری همان را برمی‌گرداند.
- سنگِ قبر یعنی: status → `gone` (نه `unknown` — saga باید بفهمد این instance
  تمام شده، نه اینکه هرگز ساخته نشده)، و provisionِ بعدی برای همان instance →
  `failed_precondition` با reasonِ `instance_gone`. هیچ provisionِ سرگردانی
  instanceِ پاک‌شده را زنده نمی‌کند.
- بعد از ری‌استارتِ agent، فهرستِ containerهای برچسب‌دار + سنگ‌قبرها کلِ حالت
  را دوباره می‌سازد. teardownی که نیمه‌کاره ماند، در حلقهٔ بعدی تمام می‌شود.

**آنچه پیاده‌سازی تصمیم گرفت (جاهایی که بالا باز مانده بود):**

- شناسهٔ instance باید `^[A-Za-z0-9][A-Za-z0-9_:-]{0,127}$` باشد: `:` مجاز است
  چون creator نام را `inst:<purchase>` می‌گذارد (قراردادها هم همین را دارند)؛
  نقطه، `/` و فاصله هنوز رد می‌شود. شناسهٔ product
  `^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`. غیر از این `invalid_argument`.
- **نامِ محلی:** شناسه هیچ‌وقت مستقیم نام نمی‌شود. یک تابع (`agent.LocalName`)
  آن را به `inst-` + ۲۴ رقمِ hexِ کوچکِ `sha256(id)` می‌برد و همین می‌شود نامِ
  container، میزبانِ DNS در health و admin_url، نامِ پوشهٔ داده و نامِ فایلِ
  سنگِ قبر. دلیل: برچسبِ DNS حداکثر ۶۳ نویسه از `[a-z0-9-]` است ولی شناسه تا ۱۲۸
  نویسه و با `:` می‌آید؛ جایگزینیِ ساده‌ی `:` با `-` نام‌های `inst:a` و `inst-a` را
  یکی می‌کرد، در حالی که ۹۶ بیتِ hash عملاً برخورد ندارد. شناسهٔ واقعی فقط در
  برچسبِ `platform.instance`، پاسخ‌ها و heartbeat می‌ماند و Tick از همان برچسب
  می‌خواند، نه از نام. سنگِ قبر خودش `instance` را هم نگه می‌دارد تا جاروی
  باقیمانده‌ها بتواند پوشه را پیدا کند. اگر containerِ پیداشده با نامِ محلی برچسبِ
  `platform.instance`ی غیرِ از شناسهٔ درخواست داشته باشد (برخورد یا container
  بیگانه)، مثلِ «unmanaged» رفتار می‌شود: دست نمی‌خورد و لاگ می‌شود.
- `title` در درخواست نادیده گرفته می‌شود: نه برچسب می‌شود نه env.
- یک قفلِ سراسریِ پذیرش (admission) بررسیِ ظرفیت و حافظه را با create پشتِ سرش
  پشت‌سرهم می‌کند؛ بدونش دو instanceِ متفاوت می‌توانستند آخرین جا را با هم ببینند.
  قفلِ هر instance جداست و instanceهای مختلف موازی کار می‌کنند.
- containerی با نامِ `inst-*` که برچسبِ `platform.managed=true` ندارد «نیست»
  حساب می‌شود (گزارش، stop و حذف نمی‌شود) و فقط لاگ می‌شود.
- سنگِ قبر یک JSON است: `{"key": "...", "at": "..."}`، با نوشتنِ موقت + fsync +
  rename. Tick دادهٔ instanceهایی را که سنگِ قبر دارند و container ندارند پاک
  می‌کند (teardownی که بعد از حذفِ container نیمه ماند).

## ۶. نگهبانی و exit code

`product/v1`: کدِ ۱ یعنی «دوباره امتحان کن»، ۷۸ (`ExitConfigInvalid`) و ۶۹
(`ExitUnsupported`) یعنی «نهایی، ری‌استارت نکن». Docker این‌ها را از هم تشخیص
نمی‌دهد. پس:

- `on-failure:MAX_RESTARTS` ری‌استارت‌های سریع را به Docker می‌سپارد و حلقه را
  محدود می‌کند (طبقِ docs، backoff از 100ms تا ۱ دقیقه).
- agent در هر دور (`TICK_EVERY`، پیش‌فرض ۵ ثانیه) هر containerِ برچسب‌دارِ
  خاموش را می‌بیند:
  - exit ۷۸ → `failed`، reason `config_invalid`؛ exit ۶۹ → `failed`،
    reason `unsupported`. دیگر start نمی‌شود.
  - `RestartCount >= MAX_RESTARTS` → `failed`، reason `crash_loop`.
  - بقیه (مثلاً بعد از ری‌بوتِ host، که `on-failure` در آن start نمی‌کند) →
    agent خودش start می‌کند، با backoffِ نمایی در حافظه.
- `reason` هیچ‌وقت خطِ لاگِ خام نیست (G-35)؛ فقط این کلمه‌های ثابت.

**آنچه پیاده‌سازی تصمیم گرفت:**

- exit ۰ هرگز نهایی نیست: یعنی محصول با خاموشیِ host متوقف شده؛ ری‌استارت
  می‌شود. `crash_loop` فقط وقتی است که exit code **غیرصفر** باشد و
  `RestartCount >= MAX_RESTARTS`، تا شمارندهٔ باقی‌مانده از crashهای قدیمی یک
  توقفِ تمیز را نهایی نکند.
- containerی که `exited` است و نهایی نیست، `provisioning` گزارش می‌شود (Tick
  دوباره start می‌کند)، نه `failed`.
- backoffِ ری‌استارتِ خودِ agent با `RESTART_BACKOFF` (۵s) شروع می‌شود، دو برابر
  می‌شود تا `MAX_RESTART_BACKOFF` (۵m)، و با یک دورِ `running` از نو شروع می‌شود.

## ۷. وضعیتِ هر instance

| Docker | سلامت (`/healthz`) | گزارش |
|---|---|---|
| سنگِ قبر، بدونِ container | — | `gone` |
| سنگِ قبر، container هنوز هست | — | `stopped` |
| نیست | — | `unknown` |
| `created` / `restarting` | — | `provisioning` |
| `running` | ۲۰۰ (`ok`/`degraded`) | `running` + `admin_url` + `public_upstream` |
| `running` | دیگر، در `STARTUP_GRACE` | `provisioning` |
| `running` | دیگر، بعد از آن | `failed`، reason `unhealthy` |
| `exited` | — | بخشِ ۶ (`failed` یا `stopped`) |
| `dead` | — | `failed` |

- `/healthz` روی `http://<نام محلی>:8080` از شبکهٔ `PRODUCT_NETWORK` خوانده
  می‌شود؛ agent باید روی همان شبکه باشد. `HEALTH_PROBE=false` (برای توسعه) یعنی
  `running` همان `running` است.
- `admin_url` = `http://<نام محلی>:8081` (نامِ محلی = `inst-` + ۲۴ hex از sha256 شناسه، بخشِ ۵) — فقط شبکهٔ داخلی؛ hub پراکسی
  می‌کند.
- `public_upstream` = `http://<نام محلی>:8082` (`PRODUCT_PUBLIC_ADDR`)، با همان شرطِ `admin_url`: فقط وقتی `running`؛ هرگز برای instanceِ غیرِ running. فقط شبکهٔ داخلی (edge همان‌جاست).
- `observed_at` همیشه ساعتِ agent (PC-11؛ و creator حالا همین را ثبت می‌کند —
  REVIEW ۳.۲).

**آنچه پیاده‌سازی تصمیم گرفت:**

- `paused` → `failed` با reason `paused`؛ `dead` → `failed` با reason `dead`؛
  `removing` → `stopped`؛ هر وضعیتِ ناشناخته → `provisioning`.
- نتیجهٔ probe را Tick در حافظه نگه می‌دارد و تا `3 × TICK_EVERY` معتبر است. جوابِ
  فرمانِ `status` از همین cache می‌خواند و فقط اگر کهنه بود یک probeِ زنده می‌زند؛
  heartbeat هرگز probe نمی‌زند و فقط از cache می‌خواند (cacheِ کهنه = ناسالم).

## ۸. heartbeat

هر `TICK_EVERY` روی `evt.v1.agent.heartbeat`:

- `capacity` = `CAPACITY` (عددِ سیاستیِ اپراتور)؛ `used` = containerهای
  برچسب‌دار بدونِ سنگِ قبر.
- `memory_free_mb` = کمترینِ دو عدد: `MemAvailable` از `/proc/meminfo`
  ([kernel docs](https://www.kernel.org/doc/html/latest/filesystems/proc.html))،
  و `MEMORY_BUDGET_MB` منهای جمعِ سقفِ حافظهٔ containerهای خودمان. دومی جلوی
  overcommit را می‌گیرد: یک رباتِ تازه‌شروع‌شده هنوز حافظه‌اش را مصرف نکرده.
- `images` = imageهای `ALLOWED_IMAGES` که واقعاً روی ماشین هستند. placementِ
  creator حالا سرورِ بدونِ image را انتخاب نمی‌کند (REVIEW ۳.۵)، پس این فهرست
  باید دقیق باشد.
- `instances` = وضعیتِ هر containerِ برچسب‌دار طبقِ بخشِ ۷.
- `draining` = `DRAINING`.

**آنچه پیاده‌سازی تصمیم گرفت:** اگر خواندنِ `MemAvailable` شکست بخورد، heartbeat
`memory_free_mb: 0` می‌گوید (placement از این سرور دوری می‌کند) و `provision`
با `internal` رد می‌شود؛ حدس نمی‌زند. Tickی که `List` یا `Images` اش شکست بخورد
heartbeat نمی‌فرستد (heartbeatِ کهنه همان علامتی است که placement می‌شناسد).

## ۹. whitelistِ image و هویتش

- `ALLOWED_IMAGES`: فهرستِ ارجاع‌های `name@sha256:<digest>` (کاما یا خط‌به‌خط).
  ارجاعِ بدونِ digest رد می‌شود؛ `agentv1.ProvisionRequest.Validate` هم همین را
  می‌خواهد.
- «روی ماشین هست» یعنی imageی که `RepoDigests` اش دقیقاً همین ارجاع را دارد
  (imageی که از registry آمده)، **یا** شناسهٔ محلی‌اش (`Id`) همان digest است
  (imageی که با `docker load` آمده و `RepoDigests` ندارد). `RepoDigests` فقط برای
  imageهای registry پر می‌شود؛ بدونِ راهِ دوم، imageی که دستی بارگذاری شده هرگز
  پیدا نمی‌شد.
- create همیشه با شناسهٔ محلیِ پیداشده انجام می‌شود (بخشِ ۱).

## ۱۰. احرازِ هویت

- هر فرمان `caller` دارد: `HMAC-SHA256(SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed), service_id)` در
  زمانِ ثابت مقایسه می‌شود — همان طرحِ creator و wallet
  (`platform-sdk-go/servicekey`). `bot_*` هرگز caller نیست.
- علاوه بر آن فقط `ALLOWED_CALLERS` (پیش‌فرض `creator`) می‌توانند فرمان بدهند:
  هیچ سرویسِ دیگری دلیلی ندارد container بسازد یا پاک کند.
- secretِ خالی → سرویس بالا می‌آید ولی همه‌چیز را رد می‌کند و در لاگ می‌گوید
  (G-32، روالِ creatord).
- NATS هنوز ACL ندارد (G-31)؛ این HMAC تنها مرز است تا G-31 حل شود.

## ۱۱. نگاشتِ خطا (errors/v1)

| حالت | کد | reason |
|---|---|---|
| caller نامعتبر یا مجاز نیست | `unauthenticated` / `permission_denied` | |
| درخواستِ بدشکل، یا `server` اشتباه | `invalid_argument` | `wrong_server` |
| image در whitelist نیست | `failed_precondition` | `image_not_allowed` |
| image روی ماشین نیست | `failed_precondition` | `image_not_present` |
| سرور در حالِ تخلیه | `failed_precondition` | `draining` |
| ظرفیت یا حافظه پر | `resource_exhausted` | `no_capacity` / `no_memory` |
| instance سنگِ قبر دارد | `failed_precondition` | `instance_gone` |
| instance با کلیدِ دیگری هست | `already_exists` | `other_key` |
| Docker در دسترس نیست | `unavailable` | |
| بقیه | `internal` (جزئیات فقط در لاگ) | |

## ۱۲. پیکربندی (env، G-60)

`SERVER_ID` (اجباری، بدونِ نقطه)، `REGION`، `CAPACITY`، `DRAINING`، `NATS_URL`،
`SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)`، `ALLOWED_CALLERS`، `DOCKER_HOST`، `ALLOWED_IMAGES`،
`DATA_ROOT`، `ENV_DIR`، `PRODUCT_NETWORK`، `PRODUCT_USER`، `PRODUCT_PLATFORM_KEY`،
`DEFAULT_MEMORY_MB` (256)، `MAX_MEMORY_MB` (2048)، `MEMORY_BUDGET_MB`، `CPUS`،
`PIDS_LIMIT`، `MAX_RESTARTS`، `TICK_EVERY` (5s)، `STARTUP_GRACE` (2m)،
`HEALTH_PROBE` (true)، `HEALTH_ADDR` (`:8089`)، `INSTANCE_ID`.

`DATA_ROOT` باید در containerِ agent **با همان مسیرِ host** mount شود: Docker
مسیرِ bind را روی host تفسیر می‌کند، نه داخلِ agent.

افزوده‌های پیاده‌سازی: `CHOWN_DATA` (پیش‌فرض true؛ دادهٔ هر instance به
`PRODUCT_USER` داده شود، نیازمندِ CAP_CHOWN)، `PROBE_TIMEOUT` (2s)،
`RESTART_BACKOFF` (5s)، `MAX_RESTART_BACKOFF` (5m). `SERVER_ID` بدونِ نقطه و
فاصله؛ هر ورودیِ `ALLOWED_IMAGES` که `@sha256:` نداشته باشد شروع را با ذکرِ
شمارهٔ ورودی رد می‌کند. جدولِ کاملِ متغیرها: `README.md`.

## ۱۳. آنچه عمداً نیست

- pull یا `docker load` — imageها از قبل روی سرورند (قرارداد).
- ساختنِ شبکه یا volume — شبکه را اپراتور یک‌بار می‌سازد؛ proxy اجازه‌اش را
  نمی‌دهد.
- secret از راهِ فایل — بخشِ ۴.
- تصمیم دربارهٔ عمرِ instance — creator تصمیم می‌گیرد، agent اجرا می‌کند
  (product/v1، CB-03).

## ۱۴. reconfigure (دامنهٔ اختصاصی؛ edge/DESIGN.md §۸)

`svc.v1.agent.<SERVER_ID>.reconfigure`، queue `agent-workers`، همان احرازِ هویت و
ترتیبِ «اول auth، بعد validation»، قفلِ هر instance و لاگِ رد‌شده‌ها.

1. instance نیست → `failed_precondition` / `not_found`؛ سنگِ قبر → `instance_gone`.
2. `key` برابرِ labelِ `platform.reconfigure_key` → `duplicate:true`، کاری نمی‌شود.
   `public_url` برابرِ labelِ `platform.public_url` (آنچه الان اجراست) → بدونِ خطا و
   بدونِ ثبتِ چیزی، وضعیتِ فعلی برمی‌گردد. reconfigure دیگری در جریان باشد:
   همان key → duplicate، key دیگر → `reconfigure_in_progress`.
3. وگرنه spec از containerِ موجود بازساخته می‌شود: همان image id، همان bind دیتا،
   همان labelها و محدودیت‌ها و کاربر و شبکه؛ envِ فعلی از `Inspect` (فقط
   `PRODUCT_PUBLIC_URL` عوض یا — اگر خالی بود — حذف می‌شود؛ مقدارها لاگ نمی‌شوند).
   دو label به‌روز می‌شوند؛ `platform.provision_key` دست‌نخورده می‌ماند تا provisionِ
   تکراریِ قدیمی هنوز duplicate باشد. جواب فوراً `provisioning` است.
4. در پس‌زمینه: stop (`StopGraceSeconds`، **بدونِ قفل**، تا status منتظر نماند) ←
   زیرِ قفل: اگر سنگِ قبر هست رها (teardown برنده است) ← remove ← create ← start.
   تا پایانِ کار Tick این container را restart نمی‌کند.
5. پیش از remove، قصد روی دیسک نوشته می‌شود: `DATA_ROOT/.reconfigure/<نام محلی>.json`
   (۰۶۰۰، temp+fsync+rename؛ شاملِ specِ کامل با env، پس هرگز لاگ نمی‌شود — همان مرزِ
   اعتمادِ پوشهٔ دیتا). با موفقیتِ create پاک می‌شود. اگر create شکست بخورد instance
   بی‌صدا گم نمی‌شود: فایل می‌ماند، status/heartbeat `failed` با reason
   `reconfigure_failed` می‌دهند (یک slot را اشغال می‌کند، حتی بعد از restartِ agent) و
   **هر Tick** با همان backoffِ restart دوباره create می‌کند، مثلِ teardownِ نیمه‌کاره.
   سنگِ قبر همیشه برنده است (فایل پاک می‌شود، teardown هم پاکش می‌کند)؛ فایل کنارِ
   containerِ موجود: اگر `platform.reconfigure_key`ِ container برابرِ keyِ فایل باشد کار
   تمام است و فایل پاک می‌شود؛ وگرنه (crash پیش از remove، یا remove شکست‌خورده)
   swap از روی فایل **ادامه می‌یابد** (stop ← remove ← create ← start، با backoff)، چون
   creator جوابِ «پذیرفته شد» گرفته و دوباره نمی‌فرستد.

## ۱۵. upgrade و job

ارتقای نسخهٔ instanceهای در حال اجرا (`upgrade`: stop-first، دروازهٔ سلامت، rollback خودکار، journal) و job یک‌بارمصرفِ migration (`job`)
در **`UPGRADE.md` (ADR-002)** طراحی شده‌اند؛ قرارداد: `platform-contracts/agent/v1/upgrade.go`. این سند (ADR-001) را عوض نمی‌کند؛
فقط `Runtime.Rename`، `Spec.{Cmd,OneShot,NoData}` و برچسب‌های `platform.upgrade_key` / `platform.prev_artifact_ref` / `platform.job*` را اضافه می‌کند
(نقشِ `-prev`/`-failed` از **نامِ** container خوانده می‌شود، نه برچسب: engine برچسبِ container ساخته‌شده را عوض نمی‌کند، rename را می‌کند).
پیاده‌سازی: `internal/agent/{upgrade,upgrade_journal,job}.go`؛ جزئیات و انحراف‌ها: `UPGRADE.md` «پیاده‌سازی بستهٔ ۱» در انتها.
