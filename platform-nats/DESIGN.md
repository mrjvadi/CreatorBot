# احرازِ هویت و مجوزِ NATS (G-31) — ADR-001

**وضعیت:** پذیرفته‌شده · ۲۰۲۶-۱۰-۳۱ · مالک: پلتفرمِ جدید (wallet، creator،
agentmanager، memberbot، ads، panel، محصول‌ها). **antispam و baseProg بیرونِ
دامنه‌اند** (G-01، AS-00، BP-00).

## ۱. مسئله

NATS هیچ auth ندارد. هر کسی که به آن برسد — از جمله هر containerِ محصولِ
اجاره‌ای، که `NATS_URL` را دارد — می‌تواند هر subjectی را صدا بزند، به هر
درخواستی جواب بدهد و هر جوابی را بخواند. چهار مسیر **هیچ** لایهٔ دیگری ندارند
(فهرستِ کامل در بخشِ ۴):

| subject | سوءاستفاده |
|---|---|
| `evt.v1.sponsor.membership` | گزارشِ عضوِ جعلی؛ ads برایش پول می‌دهد |
| `svc.v1.member.check` | پرسیدنِ عضویتِ هر کس در کانال‌های مشتری (نشتِ داده) |
| `svc.v1.sponsor.slots` | جواب‌دادن به جای ads (امضا جعل را رد می‌کند، ولی DoS می‌ماند) |
| `evt.v1.agent.heartbeat` | جعلِ وضعیتِ سرور برای placementِ creator |

بقیه HMACِ `service_key` دارند، ولی آن کلید از یک secretِ مشترک مشتق می‌شود و هر
کسی که بتواند `_INBOX.>` را subscribe کند، جوابِ دیگران را هم می‌خواند.

## ۲. تصمیم: فاز A — یک NKey برای هر نقش، با فهرستِ دقیقِ مجوز

- **NKey users در پیکربندیِ سرور**
  ([NKeys](https://docs.nats.io/running-a-nats-service/configuration/securing_nats/auth_intro/nkey_auth)):
  کلیدِ عمومی در سرور، seed فقط پیشِ سرویس. هیچ رمزِ مشترکی روی سیم نمی‌رود.
- **مجوزِ subject برای هر نقش**
  ([Authorization](https://docs.nats.io/running-a-nats-service/configuration/securing_nats/authorization)):
  `publish`/`subscribe` با `allow` — هر چیزی که نیامده ممنوع است.
- **جواب بدونِ اجازهٔ publish روی inbox:** پاسخ‌دهنده‌ها `allow_responses: true`
  می‌گیرند، یعنی فقط به `reply`ِ همان پیامی که گرفته‌اند می‌توانند بنویسند — نه
  به هر `_INBOX`ی.
- **inboxِ جدا برای هر نقش:** درخواست‌کننده با `nats.CustomInboxPrefix` روی
  `_INBOX.<نقش>` کار می‌کند و فقط اجازهٔ subscribe روی `_INBOX.<نقش>.>` دارد. پس
  هیچ نقشی جوابِ نقشِ دیگر را نمی‌بیند.
- **هیچ کاربرِ ناشناس:** `no_auth_user` تعریف نمی‌شود. پلتفرمِ جدید هنوز در
  production نیست، پس پلی برای مهاجرت لازم نیست؛ از روزِ اول بسته.
- **agentd هر سرور نقشِ خودش را دارد** (`agent-<SERVER_ID>`)، و فقط
  `svc.v1.agent.<SERVER_ID>.*` را می‌شنود: یک agent نمی‌تواند فرمانِ سرورِ دیگری
  را بدزدد.

این‌ها **با آزمایش روی nats-server ۲٫۱۰ واقعی** اثبات می‌شوند، نه فقط با مستندات
(بخشِ ۶).

## ۳. نقش‌ها و مجوزها (تنها منبعِ حقیقت: `platform-nats/roles.go`)

| نقش | subscribe | publish | پاسخ‌دهنده |
|---|---|---|---|
| `wallet` | `svc.v1.wallet.*`، `pay.>` | `pay.completed.*`، رویدادِ wallet-updated | ✅ |
| `creator` | `svc.v1.creator.*` (فهرستِ صریح، شاملِ `domain.*` و `edge.*`)، `evt.v1.agent.heartbeat`، `_INBOX.creator.>` | `svc.v1.agent.*.{provision,teardown,status,reconfigure}`، `svc.v1.wallet.{hold,capture,release,transfer,balance}` | ✅ |
| `agent-<id>` | `svc.v1.agent.<id>.{provision,teardown,status,reconfigure}` | `evt.v1.agent.heartbeat` | ✅ |
| `memberbot` | `svc.v1.member.check` | — | ✅ |
| `ads` | `svc.v1.sponsor.slots`، `evt.v1.sponsor.membership`، `svc.v1.ads.>`، `_INBOX.ads.>` | `svc.v1.creator.instance`، `svc.v1.wallet.{transfer,balance}`، `svc.v1.member.check` | ✅ |
| `panel` | `_INBOX.panel.>`، `svc.v1.panel.keys.resolve` (queue `panel`) | subjectهای مشتری و اپراتورِ creator (فهرستِ صریح، **بدونِ** `edge.*`)، `svc.v1.ads.>`، `svc.v1.wallet.balance` | ✅ |
| `edge` | `_INBOX.edge.>` | `svc.v1.creator.edge.{allow,route}` | — |
| `product` | `_INBOX.product.>`، `svc.v1.link.*.*` (فقط در queue `link`؛ AllowResponses) | `svc.v1.member.check`، `svc.v1.sponsor.slots`، `evt.v1.sponsor.membership`، `svc.v1.panel.keys.resolve`، `svc.v1.link.*.*` | — |

subject `svc.v1.creator.admin.deposits` (فهرستِ واریزهای TON و آخرین تطبیقِ زنجیره/دفتر؛
فقط‌اپراتور در خودِ creator) در همان فهرستِ صریحِ کنسول است: `panel` می‌پرسد، `creator` جواب
می‌دهد؛ `edge`، `product` و `ads` نه. creator برای خواندنِ `chain:ton` از همان
`svc.v1.wallet.balance`ِ موجود استفاده می‌کند، پس مجوزِ تازه‌ای لازم نشد.

نقش‌ها از فهرستِ کاملِ subjectهای کد ساخته شده‌اند (هر subject با فایل و خط در
گزارشِ inventory، ۲۰۲۶-۱۰-۳۱). `pay.*`ِ قدیمی هیچ فراخوانی در پلتفرمِ جدید ندارد؛
wallet آن را می‌شنود ولی هیچ نقشی اجازهٔ publish ندارد — عملاً بسته، تا وقتی
مهاجرتِ botpay تصمیم بگیرد.

## ۴. آنچه فاز A می‌بندد و آنچه نمی‌بندد

**می‌بندد:** محصول دیگر نمی‌تواند wallet، creator، agent یا ads را صدا بزند؛
هیچ‌کس جز memberbot و ads نمی‌تواند به `member.check` و `sponsor.slots` جواب
بدهد؛ هیچ‌کس جز agentها heartbeat نمی‌فرستد؛ هیچ نقشی جوابِ نقشِ دیگر را نمی‌خواند؛
اتصالِ بدونِ کلید رد می‌شود.

**نمی‌بندد (فاز B):**
- همهٔ محصول‌ها یک نقش دارند، پس محصولِ آلوده می‌تواند `evt.v1.sponsor.membership`
  را به نامِ **instanceِ دیگری** بفرستد و جوابِ `_INBOX.product.>`ِ محصولِ دیگر را
  بخواند.
- یک agent می‌تواند در payloadِ heartbeat نامِ سرورِ دیگری را بگذارد.

- زیرِ `svc.v1.link.*.*` (گفت‌وگوی ربات‌های یک مشتری، `platform-contracts/link/v1`) هر
  محصول می‌تواند هم بپرسد هم جواب بدهد، و چون همه یک نقش دارند، **باس محصول‌ها را از هم
  جدا نمی‌کند**: یک کانتینرِ آلوده می‌تواند روی آدرسِ هر ربات publish کند و، چون عضوِ
  queue `link` است، بخشی از درخواست‌های ربات‌های دیگر را بشنود (و جواب جعلی بدهد).
  آنچه جلوی سوءاستفاده را می‌گیرد HMAC در هر پیام است، زیرِ کلیدِ جفت‌سازی که فقط دو ربات
  دارند: بدونِ کلید نه درخواست پذیرفته می‌شود نه جواب باور می‌شود، و پیامِ ناموفق بی‌جواب
  می‌ماند. باقی‌مانده: شنیدنِ متنِ درخواست‌ها (chat_id/user_id) و ایجادِ تأخیر/اختلال (DoS)
  توسط کانتینرِ آلوده؛ فاز B با subject/مجوزِ هر instance این را می‌بندد.

**فاز B:** حالتِ operator/JWT؛ agentd برای هر instance یک user JWTِ کوتاه‌عمر با
signing keyِ محدود صادر می‌کند و instance در subjectها توکن می‌شود
(`evt.v1.sponsor.membership.<instance>`)، تا مجوز instance را هم ببیند. این تغییرِ
قرارداد است و جدا تصمیم گرفته می‌شود.

## ۵. پیکربندی

- هر سرویس: `NATS_NKEY_SEED` (seedِ نقش؛ secret) یا `NATS_NKEY_SEED_FILE`، و
  `NATS_INBOX_PREFIX` (مثلاً `_INBOX.creator`). هر دو را ابزار تولید می‌کند.
- `platform-sdk-go/natsx` این‌ها را می‌خواند. seedِ بدشکل → سرویس بالا نمی‌آید. بدونِ
  seed → اتصال بدونِ کلید، که سرورِ بسته ردش می‌کند (G-32 در سمتِ سرور).
- محصول‌ها seedِ نقشِ `product` را از `ENV_DIR/base.env` می‌گیرند (agentmanager
  آن را مثلِ `NATS_URL` پخش می‌کند). seed در `docker inspect` دیده می‌شود — همان
  ریسکِ پذیرفته‌شدهٔ env در agentmanager (DESIGN §۴)؛ فاز B آن را کوتاه‌عمر می‌کند.
- `platform-nats` ابزارِ `natsauth` دارد: از `roles.go` و فهرستِ سرورها،
  `nats.conf` (کلیدهای عمومی + مجوزها) و برای هر نقش یک فایلِ env با مجوزِ ۰۶۰۰
  می‌سازد. اجرای دوباره seedهای موجود را نگه می‌دارد. افزودنِ سرور = اجرای دوباره +
  `nats-server --signal reload`.
- خطای مجوز در لاگِ سرور («Permissions Violation») و در لاگِ سرویس (handlerِ
  خطای async در natsx) دیده می‌شود.

## ۶. اثبات

- تستِ `natsx` روی nats-serverِ واقعی با همین مدل: درخواست/پاسخ با inboxِ
  اختصاصی و `allow_responses` کار می‌کند؛ نقشِ بدونِ اجازه نه می‌تواند بفرستد، نه
  جوابِ نقشِ دیگر را بخواند؛ اتصالِ بدونِ کلید رد می‌شود.
- devstack با auth روشن: کلِ خرید (E2E) دوباره سبز، به‌علاوهٔ آزمون‌های منفی: نقشِ
  `product` نمی‌تواند `svc.v1.wallet.balance` را صدا بزند و نمی‌تواند
  `svc.v1.member.check` را subscribe کند.
