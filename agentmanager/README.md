# agentmanager

روی هر سرور اجرا می‌شود و تنها کارش این است که containerِ محصول‌ها را همان‌طور که
creator خواسته بالا بیاورد، نگه دارد، گزارش بدهد و پاک کند. تصمیم نمی‌گیرد چه
چیزی باید اجرا شود (`CB-03`)؛ دیتابیس ندارد؛ حافظه‌اش خودِ Docker و پوشهٔ
سنگ‌قبرهاست. طراحی و دلیل‌ها: `DESIGN.md`.

## creator چطور با آن حرف می‌زند

فرمان‌های request/reply، هر کدام برای یک سرور (`platform-contracts/agent/v1`):

```
svc.v1.agent.<SERVER_ID>.provision   ProvisionRequest → ProvisionReply
svc.v1.agent.<SERVER_ID>.teardown    TeardownRequest  → TeardownReply
svc.v1.agent.<SERVER_ID>.status      StatusRequest    → StatusReply
svc.v1.agent.<SERVER_ID>.reconfigure ReconfigureRequest → ReconfigureReply   (آدرسِ عمومیِ instance؛ DESIGN §۱۴)
svc.v1.agent.<SERVER_ID>.upgrade     UpgradeRequest   → UpgradeReply      (ارتقای نسخه؛ UPGRADE.md §۲)
svc.v1.agent.<SERVER_ID>.job         JobRequest       → JobReply          (migrationِ یک‌بارمصرف؛ UPGRADE.md §۴)
```

هر فرمان `caller` (HMAC) و `key` (idempotency) دارد؛ پاسخ در پوشش `errors/v1`
می‌آید. فرمانِ سرورِ دیگر اینجا جوابی نمی‌گیرد (no responders). هر `TICK_EVERY`
agent روی `evt.v1.agent.heartbeat` ضربان می‌فرستد: ظرفیت، رمِ آزاد، imageهای
موجود و وضعیتِ هر instance.

## ارتقای نسخه و job

`upgrade` یک instanceِ در حال اجرا را به imageِ دیگرِ همان محصول می‌برد (طراحی کامل و جدولِ crash: `UPGRADE.md`):

1. **stop-first** (یک توکنِ ربات را دو پراسس نمی‌توانند poll کنند): containerِ قدیمی stop و با `rename` به `inst-<h>-prev` می‌رود؛ containerِ جدید با **همان نامِ محلی**، همان دیتا و برچسب‌ها و imageِ تازه ساخته می‌شود (پس `admin_url` عوض نمی‌شود).
2. **دروازهٔ سلامت:** `/healthz` باید `UPGRADE_STABLE` (۱۵ ثانیه) پیاپی ۲۰۰ بدهد، داخل `UPGRADE_MONITOR` (۱۲۰ ثانیه)، بدونِ exit، restart یا OOM. exit با ۷۸/۶۹ همان لحظه رد می‌شود.
3. موفق ← `-prev` حذف. ناموفق ← جدید stop و با نامِ `inst-<h>-failed` برای `docker logs` می‌ماند، قدیمی برمی‌گردد؛ نتیجه `rolled_back` با reason (`unhealthy`، `unstable`، `crash_loop`، `config_invalid`، `unsupported`، `start_failed`، `stop_failed`، `image_not_present`) یا `failed` (`rollback_unhealthy`، `previous_lost`).
4. **نتیجه در پاسخِ فرمان نیست:** پاسخ `phase=stopping` است؛ نتیجه در heartbeat (`Instances[].Upgrade`) می‌آید و تا upgradeِ بعدی یا teardown می‌ماند. در حینِ کار `observed=provisioning`.
5. **idempotent** به‌ازای (instance، key) و (instance، imageِ هدف): همان key ← `duplicate`؛ key دیگر برای imageی که الان اجراست ← `already_current` بدونِ restart؛ upgradeِ دیگر در جریان ← `upgrade_in_progress`.
6. **بعد از هر crash** (kill -9، reboot) journal در `DATA_ROOT/.upgrade/<نام>.json` (۰۶۰۰، حاوی env؛ هرگز لاگ نمی‌شود) و **وضعیتِ واقعیِ containerها** تعیین می‌کنند چه ادامه یابد؛ هیچ‌وقت دو container، و هیچ‌وقت صفر (مگر `failed` که صریح گزارش می‌شود). تا journal بازست Tick containerِ instance را restart نمی‌کند.

`job` (فقط `migrate`) imageِ محصول را با آرگومانِ `migrate` اجرا می‌کند: بدونِ دیتا و بدونِ ظرفیت، `restart=no`، env از `base.env` ← `<product>.env` ← `<product>.migrate.env` (که فقط job می‌خواند و `PRODUCT_MIGRATE_DSN` را فقط از آن می‌گیرد؛ هیچ instanceی آن را نمی‌بیند). exit: ۰ ← `succeeded`؛ ۷۸ ← `config_invalid`؛ ۷۵ ← `locked`؛ OOM/kill ← `killed`؛ مهلت ← `timeout`؛ بقیه ← `migrate_failed`. وضعیت در `Heartbeat.Jobs` و containerِ پایان‌یافته `JOB_RETENTION` می‌ماند.

**imageِ جدید بدونِ restartِ agentd:** `ALLOWED_IMAGES_FILE=/etc/agentd/env/allowed-images` (فایلی زیرِ `ENV_DIR`، هر خط یک `name@sha256:…`) را بنویسید و `kill -HUP "$(docker inspect -f '{{.State.Pid}}' cb-agentd)"` بزنید (نه `docker kill -s HUP`: داکر آن را توقفِ دستی حساب می‌کند و container بعد از reboot بالا نمی‌آید)؛ فهرست = `ALLOWED_IMAGES` ∪ فایل. فایلِ بدشکل رد می‌شود و فهرستِ قبلی می‌ماند.

## اجرا

```sh
cp deploy/.env.example deploy/.env           # پر کنید
docker network create "$PRODUCT_NETWORK"      # یک‌بار برای هر سرور
docker build -f agentmanager/Dockerfile -t registry/agentd:<version> .   # از ریشهٔ مخزن
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up -d
```

کارهای اپراتور:

1. **شبکهٔ محصول‌ها** را یک‌بار با `docker network create <نام>` بسازید. proxyِ
   سوکت اجازهٔ ساختنِ شبکه را نمی‌دهد (DESIGN §۱۳).
2. **imageِ محصول‌ها را روی همین ماشین بگذارید** (`docker pull` یا `docker load`)؛
   agent هرگز pull نمی‌کند. بعد هر کدام را با digest در `ALLOWED_IMAGES` پین کنید.
   - imageی که از registry آمده `RepoDigests` دارد؛ مقدارِ `name@sha256:…` را از
     `docker image inspect --format '{{index .RepoDigests 0}}' <image>` بردارید.
   - imageی که با `docker load` آمده `RepoDigests` ندارد؛ agent آن را از روی شناسهٔ
     محلی‌اش (`Id`) می‌شناسد: ارجاع را `name@<Id>` بنویسید (`Id` همان
     `sha256:…` است). DESIGN §۹.
3. **فایل‌های env**: در `ENV_DIR` فایلِ `base.env` (آدرس‌ها و secretهای زیرساختِ
   همین سرور؛ نمونه: `deploy/env/base.env.example`) و برای هر محصول
   `<product>.env`. هیچ‌کدام روی NATS نمی‌آیند. `base.env` باید seedِ نقشِ `product` را هم داشته باشد (`NATS_NKEY_SEED` و `NATS_INBOX_PREFIX=_INBOX.product`، فایلِ `product.env` که `platform-nats/cmd/natsauth` می‌سازد)؛ این متغیرها در `reservedEnv` نیستند و به همهٔ محصول‌ها می‌رسند. متغیرهای `PRODUCT_*` را agent خودش
   می‌گذارد و فایل نمی‌تواند بازنویسی‌شان کند.
4. `DATA_ROOT` باید روی host و داخلِ containerِ agent **یک مسیر** باشد (compose
   همین کار را می‌کند).

NATS مرکزی است و در این compose نیست. `GET /healthz` (زنده) و `GET /readyz`
(NATS وصل و Docker جواب می‌دهد) روی `HEALTH_ADDR`؛ imageِ distroless شل ندارد، پس
healthcheckِ داخلِ container نیست.

## متغیرهای env

| متغیر | پیش‌فرض | چیست |
|---|---|---|
| `SERVER_ID` | — (اجباری) | نامِ این سرور؛ بدونِ نقطه و فاصله |
| `REGION` | خالی | منطقه در heartbeat |
| `CAPACITY` | `0` | سقفِ تعداد instance (سیاستِ اپراتور) |
| `DRAINING` | `false` | placement دیگر این سرور را انتخاب نکند |
| `NATS_URL` | `nats://127.0.0.1:4222` | |
| `NATS_NKEY_SEED` | خالی | seedِ NKeyِ نقشِ این سرویس (`SU…`)؛ **secret**، هرگز لاگ یا commit نشود. seedِ بدشکل = سرویس بالا نمی‌آید |
| `NATS_NKEY_SEED_FILE` | خالی | به‌جای seed: مسیرِ فایلِ seed (فقط یکی از این دو) |
| `NATS_INBOX_PREFIX` | خالی | پیشوندِ پاسخ‌ها، مثلاً `_INBOX.<نقش>`؛ natsauth همراهِ seed می‌نویسد |
| `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)` | خالی | خالی = بالا می‌آید ولی همهٔ فرمان‌ها رد می‌شوند (G-32) |
| `ALLOWED_CALLERS` | `creator` | سرویس‌هایی که فرمان می‌دهند (کاما/خط‌به‌خط) |
| `MONITOR_CALLERS` | `monitor` | سرویس‌هایی که فقط وضعیت کانتینرها و خط‌های خطای پاک‌شده را می‌خوانند (`svc.v1.agent.<server>.observe`)؛ فرمانی نمی‌دهند |
| `DOCKER_HOST` | سوکتِ محلی | در compose: `tcp://docker-socket-proxy:2375` |
| `ALLOWED_IMAGES` | خالی | ارجاع‌های `…@sha256:…`؛ کاما یا خط‌به‌خط؛ بدونِ digest = شروع نمی‌شود |
| `ALLOWED_IMAGES_FILE` | خالی | فایلِ اختیاریِ ارجاع‌ها (زیرِ `ENV_DIR`)؛ با SIGHUP دوباره خوانده می‌شود. فهرست = `ALLOWED_IMAGES` ∪ فایل |
| `DATA_ROOT` | — (اجباری) | مسیرِ مطلق؛ دادهٔ هر instance در `DATA_ROOT/<instance>` |
| `ENV_DIR` | `/etc/agentd/env` | `base.env` و `<product>.env` |
| `PRODUCT_NETWORK` | `platform-products` | شبکهٔ containerها (باید وجود داشته باشد) |
| `PRODUCT_USER` | `65532:65532` | `uid:gid` که محصول با آن اجرا می‌شود |
| `PRODUCT_PLATFORM_KEY` | خالی | کلیدِ عمومیِ Ed25519 (hex) برای محصول‌ها |
| `DEFAULT_MEMORY_MB` | `256` | رمِ پیش‌فرضِ هر instance |
| `MAX_MEMORY_MB` | `2048` | سقفِ رمِ درخواستی |
| `MEMORY_BUDGET_MB` | `0` | جمعِ رمِ مجاز برای همهٔ containerها؛ `0` = بدونِ بودجه |
| `CPUS` | `1.0` | سقفِ CPU هر container |
| `PIDS_LIMIT` | `256` | |
| `MAX_RESTARTS` | `5` | ری‌استارتِ `on-failure` پیش از `crash_loop` |
| `TICK_EVERY` | `5s` | دورهٔ نگهبانی و heartbeat |
| `STARTUP_GRACE` | `2m` | مهلتِ سلامت پس از start پیش از `unhealthy` |
| `PROBE_TIMEOUT` | `2s` | مهلتِ هر probe |
| `RESTART_BACKOFF`، `MAX_RESTART_BACKOFF` | `5s`، `5m` | backoffِ ری‌استارتِ خودِ agent |
| `UPGRADE_MONITOR` | `120s` | پنجرهٔ دروازهٔ سلامت از startِ containerِ جدید (۳۰s تا ۳۰۰s)؛ `UpgradeRequest.MonitorSeconds` آن را برای یک upgrade عوض می‌کند |
| `UPGRADE_STABLE` | `15s` | ۲۰۰ِ پیاپیِ لازم (۵s تا ۶۰s، کمتر از `UPGRADE_MONITOR`) |
| `UPGRADE_PROBE_EVERY` | `1s` | دورهٔ probe در دروازه (۰٫۵s تا ۵s) |
| `UPGRADE_ROLLBACK_WAIT` | `60s` | مهلتِ سالم‌شدنِ containerِ قدیمی پس از rollback (۱۰s تا ۱۲۰s) |
| `JOB_RETENTION` | `1h` | containerِ jobِ پایان‌یافته چقدر بماند (لاگ و گزارشِ heartbeat) |
| `HEALTH_PROBE` | `true` | `false` برای توسعه: `running` همان `running` است |
| `CHOWN_DATA` | `true` | دادهٔ instance به `PRODUCT_USER` داده شود (نیازمندِ root/CAP_CHOWN) |
| `HEALTH_ADDR` | `:8089` | `/healthz`، `/readyz` |
| `INSTANCE_ID` | تصادفی | هویتِ این پراسس در health |

مقدارِ secretها و env هرگز لاگ نمی‌شود؛ لاگِ شروع فقط تعداد imageهای مجاز، شبکه،
`DATA_ROOT` و schemeِ `DOCKER_HOST` را نشان می‌دهد.

## تست

```sh
go vet ./... && go test -race -count=1 ./...

# NATS واقعی با runtimeِ ساختگی (اگر nats-server در PATH باشد)
go test -count=1 -v -run Integration ./cmd/agentd

# Dockerِ واقعی: به image محلیِ nats:2.10-alpine نیاز دارد؛ فقط containerِ خودش را لمس می‌کند
AGENT_TEST_DOCKER=1 go test -count=1 -v -run 'Integration|EndToEnd|E2E' ./...

# upgrade/rollback/job روی Dockerِ واقعی: imageها را خودِ تست از یک باینریِ استاتیک (internal/agent/testdata/probe)
# با `docker import` می‌سازد (pull ندارد) و agent را فقط روی containerهای خودش محدود می‌کند.
# (TestE2EDocker هر containerِ managed روی ماشین را می‌بیند؛ روی ماشینی که devstack دارد اجرا نکنید.)
AGENT_TEST_DOCKER=1 go test -race -count=1 -v -run 'DockerReal' ./internal/agent
AGENT_TEST_DOCKER=1 go test -count=1 -v -run Integration ./internal/docker

# NATS واقعی برای سرو‌شدنِ upgrade/job روی subjectها
PATH=$HOME/.tgagent-trial/bin:$PATH go test -race -count=1 ./cmd/agentd
```

جدولِ crash (C1–C13 در `UPGRADE.md §۲.۶`) در `internal/agent/upgrade_crash_test.go` است: fake engine از nامین فراخوانیِ
تغییردهنده به بعد همه‌چیز را رد می‌کند (agent مرده)، agentِ تازه روی همان دیسک و engine بالا می‌آید، و روی هر فراخوانی ناتغییرها
(هرگز دو container، `-prev` پیش از دروازه حذف نمی‌شود) چک می‌شوند. یک sweep همهٔ نقطه‌ها (قبل/بعدِ هر فراخوانی) را روی مسیرِ سالم و مسیرِ rollback می‌زند.

## وضعیت

| قطعه | وضعیت |
|---|---|
| `internal/agent` — provision، teardown، status، tick | ✅ تست‌شده با runtimeِ ساختگی (`-race`) |
| `internal/agent` — upgrade، journal، بازیابی، job (`upgrade*.go`، `job.go`) | ✅ جدولِ crash، sweep، دروازه، job با fake؛ و Dockerِ واقعی (upgrade بین دو image، rollback از imageِ هرگز-سالم، kill وسطِ کار، exitcodeهای job) |
| `internal/docker` — کلاینتِ Engine API (+`rename`، `Cmd`، `restart=no`) | ✅ تست‌شده با httptest و روی Dockerِ واقعی |
| SIGHUP برای `ALLOWED_IMAGES_FILE` | ✅ سیگنالِ واقعی در تست |
| E2E روی devstack با imageِ عمداً خراب | ⬜ بستهٔ ۵ |
| `internal/auth`، `internal/envfile` | ✅ تست‌شده |
| `cmd/agentd` — config، serve، heartbeat، health | ✅ تست‌شده روی nats-server واقعی |
| جریانِ کامل روی Dockerِ واقعی | ✅ `TestE2EDocker` (بالا آمدن، heartbeat، teardown، پاک‌شدنِ دیتا) |
| Dockerfile و compose | ✅ `docker compose config` معتبر است؛ build به دسترسی به registry نیاز دارد |
| اجرا در کنار creator و NATSِ مرکزیِ واقعی | ⬜ هنوز اجرا نشده |

## آنچه عمداً نیست

pull یا `docker load`، ساختنِ شبکه یا volume، secret از راهِ فایل، و تصمیم دربارهٔ
عمرِ instance؛ دلیل‌ها در [DESIGN §۱۳](DESIGN.md).

Gated Docker tests need a named network first: `docker network create agent-test-net` (bridge/host are refused by LAW-AGENT-REG-01).
