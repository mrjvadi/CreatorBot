# nilagent

دستیار تلگرام («نیل») برای گفت‌وگوی خصوصی و گروه‌ها: با مدل `aiFree` از 9router گفت‌وگو می‌کند، در وب
جست‌وجو می‌کند، صفحه باز می‌کند، عکس صفحه می‌گیرد، چیزها را به خاطر می‌سپارد،
یادآوری می‌فرستد، حساب می‌کند و فایل متنی می‌خواند. شخصیت، دسترسی و کلید هر
قابلیت از پنل تنظیم می‌شود. طرح کامل: `SPEC.md`.

## بخش‌ها
| بخش | کار |
|---|---|
| `nilagentd` | ربات، حلقهٔ عامل، ابزارها، API پنل، پراکسی خروجی |
| `nilagent-searxng` | جست‌وجوی وب (فقط nilagentd به آن دسترسی دارد) |
| `nilagent-browser` | مرورگر بی‌سر؛ هیچ راهی به بیرون ندارد جز پراکسی nilagentd |

این سرویس صفحه‌های ناشناس وب را می‌خواند، برای همین هیچ کلیدی از کیف پول و سازنده ندارد. روی
NATS فقط وقتی مدیریت روشن شود وصل است و تنها می‌تواند از `nilopsd` بپرسد (پایین‌تر). همهٔ درخواست‌های خروجی وب از یک
شماره‌گیر محافظت‌شده می‌گذرد (فقط http و https روی درگاه ۸۰ و ۴۴۳، بدون
نشانی داخلی).

## گروه‌ها (نسخهٔ ۲)
- پیش‌فرض `groups.mode = all` است: هر گروهی که ربات را اضافه کند جواب می‌گیرد و مدیر پلتفرم
  یک بار خبردار می‌شود. برای محدود کردن، در پنل `approved` یا `off` بگذارید یا گروه را مسدود کنید.
  سقف پیش‌فرض هر گروه 200 و هر نفر 20 جواب در روز است.
- صدا زدن: `@username`، ریپلای به پیام ربات، یا «نیل» در اول یا آخر جمله یا بعد از ویرگول.
- برای دیدن پیام‌هایی که فقط اسم در آن‌هاست، در BotFather دستور `/setprivacy` را روی
  `Disable` بگذارید و ربات را دوباره به گروه اضافه کنید.
- مدیرهای گروه با `/nil` لحن، زبان، اسم‌ها، قوانین، قابلیت‌ها و سقف را تنظیم می‌کنند.

## قیمت‌ها
قیمت دلار، طلا، سکه و رمزارز فقط از baseProg (`/v1/currency/symbol`) و به تومان گفته می‌شود.
نرخ رسمی، نیما، 4200 و 28500 در این منبع نیست و ربات همین را می‌گوید.

## حافظه، خبر، راستی‌آزمایی و بانک دانش (نسخهٔ ۲)
- نیل فقط از حرف‌های خود شخص در گفت‌وگوی خصوصی چیزی یاد می‌گیرد. جنسیت فقط وقتی خودش
  بگوید، و سلامت، مذهب، قومیت و گرایش سیاسی هرگز. با `/memory` دیدن، اصلاح، پاک‌کردن و
  توقف. در گروه چیزی از پروفایل استفاده یا نشان داده نمی‌شود.
- خلاصهٔ روزانهٔ خبر در تنظیمات هر شخص روشن می‌شود (ساعت 8، 12، 18 یا 21، به وقت تهران).
- درستی هر ادعا با دست‌کم دو ناشر مستقل (یا یک منبع رسمی) سنجیده می‌شود و نتیجه با تاریخ
  در بانک می‌ماند. بانک مشترک است و فقط از صفحه‌هایی پر می‌شود که خوانده شده‌اند.
- تازه‌سازی بانک شب‌ها (1 تا 7) و حداکثر 200 فراخوانی مدل در روز؛ از پنل تنظیم می‌شود.
- مهاجرت `0003` افزونهٔ `pg_trgm` را می‌سازد؛ کاربر مهاجرت باید مالک پایگاه داده باشد.
- سقف پاسخ همهٔ گروه‌ها با هم 3000 در روز است (`groups.daily_limit`).

## ابزارهای روزمره، دانلود و لینک (نسخهٔ ۲، مرحلهٔ C)
- آب‌وهوا، ترجمه، لغت‌نامه، فیلم، موسیقی، فال، لطیفه و نمودار قیمت از baseProg می‌آیند؛ تبدیل، تقویم و تعطیلات،
  ساعت جهانی، قرعه و تاس و نظرسنجی گروه در خود سرویس‌اند. هر کدام کلید جدا دارد.
- مدل هر بار فقط ابزارهای مرتبط با پرسش را می‌بیند (حداکثر 10).
- «دانلود کن» با لینک مستقیم: فایل در تلگرام فرستاده می‌شود. بالای 50 مگابایت (تا 500) لینک CDN داده می‌شود.
  لینکی که خود کاربر نوشته بی‌پرسش، لینک نقل‌شده فقط با دکمه.
- فایلِ فرستاده‌شده (حداکثر 20 مگابایت) فقط با دکمه لینک عمومی می‌شود. صفحهٔ وب، برنامه و اسکریپت برای غیر مدیر لینک نمی‌شود.
- پیش‌فرض: مدیر بدون سقف روزانه و لینک ماندگار؛ بقیه دانلود تا 50 مگابایت و 10 بار در روز، لینک خاموش؛ لینک دیگران 30 روز.
- صفحهٔ «سرویس‌ها»ی پنل: مدل گفتگو، تصویر، صدا و پیاده‌سازی ویس. بدون سرویس، ابزارش عرضه نمی‌شود.

برای لینک‌ها در `.env`: `NILAGENT_CDN_URL` (آدرس عمومی CDN، همان `CDN_PUBLIC_BASE_URL` در baseProg) و
`NILAGENT_SEAL_KEY` (خروجی `openssl rand -hex 32`، برای نگه داشتن کلید سرویس‌ها). کانتینر HTTP سرویس baseProg باید
پورت 8095 (سرور بارگذاری CDN) را هم روی شبکهٔ `nil-baseprog` گوش بدهد. ولوم `nilagent-files` فایل‌های موقت را نگه می‌دارد.

## شکل جواب‌ها
ربات اول با یک خط کوتاه روی پیام پاسخ می‌دهد، همان پیام با پیشرفت کار ویرایش و آخرش به جواب تبدیل می‌شود (اگر جواب
زیر 700 میلی‌ثانیه آماده شود، مستقیم فرستاده می‌شود). جواب با rich message تلگرام چیده می‌شود: تیتر، جدول، کد با زبان،
بخش‌های تاشو و «منابع» تاشو؛ اگر تلگرام نپذیرد همان متن با HTML ساده می‌رود. کلید `rich_answers` آن را خاموش می‌کند.

## ساخت
از ریشهٔ مخزن:

```sh
docker build -f nilagent/Dockerfile -t creatorbot/nilagentd:<version> .
```

## نصب
هیچ‌کدام هنوز روی سرور اجرا نشده است. همه در `/opt/creatorbot`.

1. توکن ربات را از BotFather بگیرید. توکن را فقط در `.env` سرور بگذارید؛ اگر
   جایی در گفت‌وگو یا فایلی نوشته شده، اول در BotFather عوضش کنید.
2. در 9router یک کلید تازه فقط برای همین سرویس بسازید.
3. `deploy/compose.nilagent.yml` و پوشهٔ `deploy/searxng/` را کنار
   `docker-compose.yml` کپی کنید (`./searxng/settings.yml`) و
   `compose.nilagent.yml` را **بعد از** فایل‌های قبلی به `COMPOSE_FILE` اضافه کنید.
4. در `.env` این‌ها را بگذارید (رمز پایگاه فقط حرف و رقم):

   | نام | مقدار |
   |---|---|
   | `NILAGENT_BOT_TOKEN` | توکن ربات |
   | `NILAGENT_LLM_API_KEY` | کلید 9router این سرویس |
   | `NILAGENT_DB_PASSWORD` | رمز نقش `nilagent_svc` |
   | `NILAGENT_SEARXNG_SECRET` | خروجی `openssl rand -hex 32` |
   | `PLATFORM_ADMINS` | شناسهٔ عددی تلگرام مدیرها (از قبل هست) |
   | `PRODUCT_PLATFORM_KEY` | کلید عمومی پلتفرم (از قبل هست) |

5. شبکهٔ `ninerouter_ai` باید از قبل باشد و کانتینر `9router` روی آن.
6. قیمت‌ها: در صفحهٔ baseProg پنل یک کلید API تازه فقط برای این سرویس بسازید. یک شبکهٔ
   داخلی فقط میان این سرویس و baseProg بسازید و کانتینر HTTP آن را وصلش کنید:

```sh
docker network create --internal nil-baseprog
docker network connect nil-baseprog baseprog-app-1
```

   اتصال دستی با ساخت دوبارهٔ کانتینر baseProg از بین می‌رود؛ همین شبکه را در override سرور
   baseProg هم اضافه کنید. کلید را با نام `NILAGENT_BASEPROG_KEY` در `.env` بگذارید. خالی باشد،
   ربات می‌گوید قیمت‌ها وصل نیست (شبکه باز هم باید ساخته شده باشد).

7. پایگاه داده:

```sh
set -a; . ./.env; set +a
docker exec -i cb-postgres psql -U postgres -c 'create database nilagent'
export PRODUCT_MIGRATE_DSN="postgres://postgres:$PG_PASSWORD@postgres:5432/nilagent?sslmode=disable"
docker compose run --rm -e PRODUCT_MIGRATE_DSN -e PRODUCT_JOB=migrate -e PRODUCT_ID=nilagent -e PRODUCT_VERSION=1 nilagentd migrate
{
  printf "\\set password '%s'\n" "$NILAGENT_DB_PASSWORD"
  echo "create role nilagent_svc login password :'password' in role nilagent_app;"
  echo "revoke connect on database nilagent from public;"
  echo "grant connect on database nilagent to nilagent_svc;"
} | docker exec -i cb-postgres psql -U postgres -v ON_ERROR_STOP=1 -d nilagent
unset PRODUCT_MIGRATE_DSN
docker compose up -d nilagent-searxng nilagent-browser nilagentd paneld
```

8. در تلگرام `/start` بزنید. پیش‌فرض دسترسی فقط مدیرهاست. در پنل، صفحهٔ دستیار
   وضعیت مدل، جست‌وجو و مرورگر را نشان می‌دهد.

برای هر ارتقا، پیش از بالا آوردن نسخهٔ تازه `nilagentd migrate` دوباره اجرا شود.
`backup.sh` پایگاه `nilagent` را اگر ساخته شده باشد خودش پشتیبان می‌گیرد.

### گروه‌ها
ربات فقط وقتی صدایش کنند جواب می‌دهد و در گروه حافظه و یادآوری ندارد. پیام‌هایی که او را
صدا نمی‌زنند ذخیره نمی‌شوند؛ 20 پیام آخر تا 30 دقیقه فقط در حافظهٔ برنامه می‌ماند.

## مدیریت پلتفرم از راه نیل (SPEC-4، مرحلهٔ E1)
مالک در گفت‌وگوی خصوصی می‌پرسد و نیل جواب می‌دهد. مدل هیچ نقشی ندارد: عبارت‌ها را کد می‌خواند
(`internal/manage/words.json`)، کار را `nilopsd` انجام می‌دهد و متن‌ها را هم او از رکورد سرویس‌ها می‌سازد.

| عبارت | کار | سطح |
|---|---|---|
| `/ops` یا «منوی مدیریت» | سه دکمه: وضعیت، خطاها، آمار | خواندن |
| «وضعیت سرویس‌ها» | ربات‌ها، سرورها، سرویس‌های خاموش، هشدار و خطای باز | خواندن |
| «خطاهای آخر» | 5 خطای باز آخر | خواندن |
| «آمار امروز» | کاربر و ربات تازه، خرید، درآمد | خواندن |
| «کاربر 123456» | فعالیت کاربر و ربات‌هایش | خواندن |
| «وضعیت @name_bot» یا «نسخهٔ @name_bot» | یک ربات و نسخهٔ نصب‌شده | خواندن |
| «ری‌استارت @name_bot» | خاموش و روشن کردن ربات | تغییر، با یک دکمه (2 دقیقه اعتبار، یک بار) |

برداشت، پول، قیمت، توکن، ادمین‌ها، حذف، دسترسی، آرشیو، اکانت تلگرام، سرور و روشن/خاموش کردن
قابلیت‌ها از اینجا انجام نمی‌شوند؛ نیل صفحهٔ پنل را می‌دهد. (سوییچ قابلیت‌ها مسیر نوشتن تازه
می‌خواهد و در E1 نیست.)

سه قفل دارد و هر سه لازم است: `OPS_OWNERS` (خالی یعنی همه‌چیز رد می‌شود)، کلید «مدیریت» در
تنظیمات (`features.management`، پیش‌فرض خاموش) و پیام تایپی خود مالک در گفت‌وگوی خصوصی.
`nilopsd` فقط اولی را می‌بیند. سقف‌ها: 20 درخواست در دقیقه و 6 ری‌استارت در ساعت.

**اگر خود nilagentd تسخیر شود** (صفحه‌های ناشناس می‌خواند): می‌تواند خودش را مالک معرفی کند،
همهٔ خواندنی‌های جدول بالا را بگیرد (از جمله ربات‌های هر کاربر، تا 20 بار در دقیقه) و ربات‌ها
را ری‌استارت کند، چون دکمهٔ تأیید از دست خود او می‌گذرد (تا 6 بار در ساعت و هر ربات حداکثر دقیقه‌ای
یک بار). بیشتر از این نه: پول، توکن، ادمین، حذف و دیپلوی در فهرست nilopsd و مجوز NATS نیستند.
بستن فوری: `OPS_OWNERS` را خالی کنید و `docker compose up -d nilopsd`.

### نصب در production (هر کدام با اجازهٔ مالک)
1. `platform.sh <نام> nilopsd nilagentd` (گیت، باینری و ایمیج).
2. کلید NATS نقش‌های تازه: `natsauth gen -dir nats-auth -servers <SERVER_ID>` (seedهای قبلی عوض
   نمی‌شوند)، کپی `nats.conf` و `auth.conf` به `nats-auth/server/`، سپس
   `kill -HUP "$(docker inspect -f '{{.State.Pid}}' cb-nats)"`. هرگز `docker kill -s HUP`.
   (`platform-publish.sh` همین کار را می‌کند.)
3. پایگاه جدای nilopsd، که nilagentd به آن دسترسی ندارد:

```sh
docker exec -i cb-postgres psql -U postgres -c 'create database nilops'
docker compose run --rm -e NILOPS_MIGRATE_DSN="postgres://postgres:$PG_PASSWORD@postgres:5432/nilops?sslmode=disable" nilopsd migrate
{ echo "\\set password '$NILOPS_DB_PASSWORD'"
  echo "create role nilops_svc login password :'password' in role nilops_app;"
  echo "revoke connect on database nilops from public;"
  echo "grant connect on database nilops to nilops_svc;"
} | docker exec -i cb-postgres psql -U postgres -v ON_ERROR_STOP=1 -d nilops
```

4. در `.env`: `NILOPS_DB_PASSWORD`، `OPS_OWNERS` (شناسهٔ تلگرام مالک) و `NILOPS_SERVICE_KEY`.
   کلید مشتق‌شده است و خود راز اصلی به nilopsd داده نمی‌شود:

```sh
K="$(grep '^SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)=' .env | cut -d= -f2-)" python3 -c 'import hmac,hashlib,os;print(hmac.new(os.environ["K"].encode(),b"nilops",hashlib.sha256).hexdigest())'
```

5. `deploy/compose.nilops.yml` را کنار بقیه بگذارید و بعد از `compose.monitor.yml` و
   `compose.nilagent.yml` به `COMPOSE_FILE` اضافه کنید. متغیری در creator و monitor لازم نیست: `nilops` در هیچ‌کدام مدیر نیست و فقط همان چند پرسش،
   ری‌استارت و سابقهٔ `nil.*` برایش باز است (`creator/internal/api/nilops.go`، `monitor/internal/api/api.go`)؛
   پس نسخهٔ تازهٔ creatord و monitord لازم است.
6. `docker compose up -d nilopsd creatord monitord nilagentd`، سپس در پنل کلید «مدیریت» را روشن کنید.

`backup.sh` تازه پایگاه `nilops` را هم (اگر ساخته شده باشد) پشتیبان می‌گیرد؛ آن را روی سرور کپی کنید.

## متغیرها
| نام | توضیح |
|---|---|
| `AGENT_BOT_TOKEN(_FILE)` | توکن ربات |
| `LLM_BASE_URL` | پیش‌فرض `http://9router:20128/v1` |
| `LLM_API_KEY(_FILE)`, `LLM_MODEL` | پیش‌فرض مدل `aiFree` |
| `BASEPROG_URL`, `BASEPROG_API_KEY(_FILE)` | منبع قیمت‌ها |
| `CDN_URL`, `CDN_UPLOAD_URL` | آدرس عمومی لینک‌ها و سرور بارگذاری CDN؛ خالی = بدون لینک |
| `TEMP_DIR` | پوشهٔ موقت دانلود، پیش‌فرض `/var/tmp/nil` |
| `SEAL_KEY(_FILE)` | 64 نویسهٔ hex برای رمز کردن کلید سرویس‌ها |
| `SEARX_URL`, `BROWSER_URL` | خالی = آن قابلیت در دسترس نیست |
| `PROXY_ADDR` | پراکسی خروجی مرورگر |
| `DATABASE_URL` | اتصال سرویس |
| `PRODUCT_MIGRATE_DSN` | فقط برای `migrate` |
| `PLATFORM_PUBLIC_KEY`, `PLATFORM_ADMINS` | ورود پنل |
| `ADMIN_ADDR`, `HEALTH_ADDR` | پیش‌فرض `:8101` و `:8100` |
| `NIL_MUSE_TOKEN(_FILE)` | کلید مستقل خواندن `GET /muse/v1/status` روی شنوندهٔ داخلی: خروجی `openssl rand -hex 32`؛ خالی یا نامعتبر یعنی بسته. فقط `Authorization: Bearer …`؛ اطلاعات تجمیعی بدون نام/پیام/قوانین و با `Cache-Control: no-store`. |

paneld: `NILAGENT_ADMIN_URL` (نباشد، وضعیت ۵۰۳ است).

## آزمون
```sh
NILAGENT_TEST_OWNER_DSN=postgres://…/postgres go test ./...
```
تلگرام، مدل و جست‌وجو در آزمون‌ها ساختگی‌اند. آزمون مرورگر واقعی:

```sh
docker run --rm -d --name nilagent-live-browser --network host <headless-shell> \
  --proxy-server=http://127.0.0.1:3199 --proxy-bypass-list=<-loopback>
LIVE_BROWSER_URL=http://127.0.0.1:9222 LIVE_PROXY_ADDR=127.0.0.1:3199 go test ./internal/browser -run Live -v
docker stop nilagent-live-browser
```

## Three things that shape answers, and how they differ

| | What it holds | Who writes it | Where it goes |
|---|---|---|---|
| Memory (`remember`) | facts about one person ("I am vegetarian") | that person | their own chat's prompt |
| Group rules (`/nil rules`) | the group's own rules, any text | its administrators | the group's prompt |
| Standing requests (`keep_request`) | how Nil should behave from now on: name, phrase → reply, reaction, style, habit | a person for themself; an administrator for the group | code (phrases, reactions) and a marked block of the prompt |

One wish is stored once: after `keep_request`, `remember` refuses in the same run. Requests are checked when kept and again when used
(`internal/requests`, word lists in `words.json`).

## Short answers, one answer for everybody, wishes (SPEC-8)

* The model writes a short visible part, then `:::more` (stored, opened by a button) and, for a question that stands alone, one
  `:::keep` line. `internal/shape` strips every mark, also a broken one, and code enforces the length.
* A question that stands alone is run without anything about the asker, the talk or the group, so its answer may be shared. It is a
  `knowledge` entry with a validity bounded by kind (`internal/bank/shared.go`) and is found by key, by code (`score.go`) or, in
  doubt, by one tiny request. `learned` holds only message kinds, small talk and live recipes.
* Buttons live in the `answers` table (30 days). Sources are kept, never shown unasked, and no address goes to the model.
* A wish for later is read by code where the time is clear (`internal/wish`), else by `set_reminder`; a `market_price` or `weather`
  wish is fetched at its time without the model.
* Panel changes: `API-4.md`.

## Learned answers and manners (SPEC-7)

No phrase or answer is written by hand. A message goes to the model once; then one separate call (`internal/learned/prompt.md`) that holds
only that message says what it is, and for small talk returns ready answers and other wordings. They are kept in Postgres
(`learned`, `learned_phrases`) with an in-process copy, and the same meaning is answered from there with no model call.

* Order: the person's and group's standing requests, memory, plain sums and prices, the knowledge bank, the model.
* Never kept: messages with a number, address, mention or the writer's name, replies to other people, files, voice, messages that lean on the
  previous turn, wishes for later, signs of distress. Personal and unsafe messages are remembered only as hashes, so they are not asked again.
* Small talk may also match by `pg_trgm` (0.72, same negation words). Facts are the knowledge bank's (SPEC-8).
* A `live` message keeps only its read-only tool, which code calls before the one model call.
* What code keeps in its own hands (`internal/learned/safety.json`): crossed lines, known prompt probes, distress signs, the administrator's
  "leave them alone" / "forgive", "that is wrong". Rudeness steps, flood limit and rotation are held in memory and start fresh after a restart.
* What is learned is keyed to a fingerprint of persona, group rules and standing requests, so a change of tone learns anew. Known prompt probes
  are refused by code whether the memory is on or off.

## Tokens, calls and a spent quota

* Every step sends everything again, so a prompt is bounded (`internal/agent/budget.go`): the earlier turns that fit 480
  characters, 240 characters of memories, 6 facts, 500 characters of what a group said, search results of 90+130 characters, pages
  cut to the passages that match (1400, 900, then 500 characters), older results cut to 300. A run is meant to take under 8000
  tokens (2000 without tools): once another round of tools would not fit, the model is asked to answer. Requests carry
  `reasoning_effort: low` and `max_tokens: 2000`; an endpoint that refuses them by name is not sent them again.
  `TestOneStepStaysWithinItsBudget` and `TestAQuestionStaysWithinItsBudgetWithRealInputs` hold the budgets.
* A first private message costs the answer and at most one side call: learning about the person when they speak of themself, else the shared
  lesson (none when pages were read; the knowledge bank takes those).
* Everything that asks the model goes through `llm.Breaker`; a limited panel provider is skipped on its own.

Real-model checks run only when asked for (`NILAGENT_LIVE_LLM`, `NILAGENT_LIVE_MODEL`, `NILAGENT_LIVE_KEY`, `NILAGENT_LIVE_PAUSE`):
`go test ./internal/bot -run TestLiveRequests -v` (standing requests) and
`go test ./internal/bot -run TestLiveMemory -v -timeout 3h` (60 messages, then the same reworded: model calls, matches to check, 30 learned
answers to read).
`go test ./internal/bot -run 'TestLiveShort$' -v -timeout 1h` (short and shared answers and wishes; at most `NILAGENT_LIVE_MAX`
HTTP requests, default 40, retries included; `NILAGENT_LIVE_SEARCH` names a SearXNG).

## دکمه‌های منوها

`/platform-bots/nil/` در پنل: جابه‌جایی، نام، رنگ، برداشتن و افزودن دکمه روی منوها و صفحه‌های ثابت Nil (نه دکمه‌های زیر جواب‌ها). `nilagentd` خودش ویرایشگر و صفحه را می‌دهد (`nilagent/web` → `internal/web/dist`) و چیدمان را در جدول‌های مهاجرت `0008` نگه می‌دارد. اعلان دکمه‌ها: `internal/bot/declared.go`، با آزمون پوشش در `internal/bot/buttons_test.go`. کلید `own_buttons` در قابلیت‌ها.

ترتیب نصب: `nilagentd migrate` → `nilagentd` → `paneld`. ساخت صفحه: `cd nilagent/web && npm ci && npm run build`.
