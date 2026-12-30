# دامنهٔ اختصاصی و لبهٔ عمومی (edge) — ADR-001

**وضعیت:** پذیرفته‌شده · ۲۰۲۶-۱۰-۳۱ (تصمیم‌های مالک در بخشِ ۱۲)

## ۱. خواستهٔ مالک (۲۰۲۶-۱۰-۳۱)

| | تصمیم |
|---|---|
| پنلِ ادمینِ ربات | **فقط** روی دامنهٔ پلتفرم (همان hub) |
| صفحه/سایتِ عمومیِ ربات (Mini App، صفحهٔ دانلود) | روی دامنهٔ خودِ مشتری هم |
| لینک‌هایی که ربات می‌دهد (مثلاً اشتراکِ VPN) | با دامنهٔ خودِ مشتری |
| webhookِ تلگرام | نه |

## ۲. امروز چه هست و چه نیست

- قراردادِ محصول (`product/v1`) فقط پورتِ سلامت (`:8080`) و پنل (`:8081`) دارد، هر
  دو فقط شبکهٔ داخلی؛ هیچ پورتِ عمومی و هیچ «آدرسِ عمومیِ من» نیست.
  `PRODUCT_PANEL_URL` آدرسِ hub است، نه ربات.
- agentmanager فقط `provision`/`teardown`/`status` دارد؛ هیچ راهی برای عوض‌کردنِ
  envِ یک ربات در حالِ اجرا نیست.
- هیچ محصولی امروز سطحِ عمومی ندارد (uploader فقط تلگرام است). محصولِ VPN در نسلِ
  جدید هنوز نیست؛ الگوی tgCreator برای لینکِ اشتراک «یک آدرسِ پایه + مسیر» است
  (`internal/vpn/hiddify.go:98`).
- کوکیِ hub بدونِ `Domain` است (فقط همان host)، پس پنل روی دامنهٔ دیگر خودبه‌خود
  کار نمی‌کند — همان چیزی که می‌خواهیم.
- هیچ قانونی برای TLS، لبه یا دامنه در `rules/` نیست.

## ۳. الگوی صنعت (منبع‌دار)

همه یک الگو دارند: مشتری یک **CNAME** به هدفِ ثابتِ پلتفرم می‌گذارد (برای ریشهٔ
دامنه **A**)، و یک **TXT** برای اثباتِ مالکیت؛ گواهی بعد از آنکه DNS به پلتفرم
اشاره کرد صادر می‌شود؛ توکن با هر افزودنِ دوباره عوض می‌شود.
[Vercel](https://vercel.com/docs/domains/working-with-domains/add-a-domain)،
[Fly.io](https://docs.fly.io/networking/custom-domain)،
[Cloudflare for SaaS](https://developers.cloudflare.com/cloudflare-for-platforms/cloudflare-for-saas/start/getting-started/)
و [pre-validation با TXT](https://developers.cloudflare.com/cloudflare-for-platforms/cloudflare-for-saas/domain-support/hostname-validation/pre-validation/).

## ۴. معماری

```
کاربرِ نهایی ──HTTPS──▶ edged (80/443) ──HTTP داخلی──▶ inst-<hash>:8082 (PRODUCT_PUBLIC_ADDR)
                          │  گواهی: certmagic، فقط با اجازهٔ creator
                          └─ مسیر: host → instance → سرور، از creator (NATS، با cache)
```

- **`edged`** سرویسِ تازه، به Go، با [CertMagic](https://github.com/caddyserver/certmagic)
  — همان موتورِ TLSِ Caddy. «On-Demand TLS» فقط با یک تصمیم‌گیرِ اجباری
  ([Caddy: on-demand TLS](https://caddyserver.com/docs/automatic-https#on-demand-tls) —
  «must be both enabled and restricted to prevent abuse»): edged برای هر نامِ
  ناشناس از creator می‌پرسد «این دامنه تأییدشده و فعال است و DNSاش واقعاً به ما
  اشاره می‌کند؟» و فقط با «بله» گواهی می‌گیرد. بدونِ این، هر کسی با گذاشتنِ یک نام
  روی IPِ ما سهمیهٔ Let's Encrypt را می‌سوزاند.
- چرا CertMagic و نه Caddyِ جدا: یک باینری، تصمیم و مسیریابی در همان کد، و
  پیکربندیِ هم‌گام‌سازی (admin API) لازم نیست. Traefik قلابِ «ask» ندارد
  ([HTTP provider](https://doc.traefik.io/traefik/reference/install-configuration/providers/others/http/)).
- edged هرگز `X-Forwarded-*`ِ ورودی را باور نمی‌کند و خودش می‌سازد
  ([RFC 7239 §8.1](https://www.rfc-editor.org/rfc/rfc7239)). hostی که در جدول نیست
  → ۴۲۱/۴۰۴. **مسیرِ پنل هرگز از edged سرو نمی‌شود**؛ edged فقط به پورتِ عمومی
  (`:8082`) وصل می‌شود، نه `:8081`.

## ۵. دامنه‌ها، تأیید و چرخهٔ عمر

- **زیردامنهٔ پیش‌فرض** برای هر instance، بدونِ کارِ مشتری:
  `<slug>.<BOTS_DOMAIN>` (slug تصادفی و ثابت، نه نامِ ربات که عوض می‌شود).
- **دامنهٔ مشتری:** در پنل اضافه می‌شود. پنل می‌گوید:
  - `CNAME vpn.customer.com → edge.<BOTS_DOMAIN>` (برای ریشهٔ دامنه: `A` به IPِ لبه)،
  - `TXT _platform-verify.vpn.customer.com = pv1-<۳۲ بایت تصادفی>`.
  زیردامنه را پیشنهاد می‌کنیم، نه ریشه.
- **وضعیت‌ها:** `pending → verified → active → dangling → removed`.
  - `verified`: TXT درست است (از چند resolver).
  - `active`: CNAME/A هم به لبه اشاره می‌کند → اجازهٔ گواهی.
  - هر ۶ ساعت دوباره بررسی؛ اگر DNS دیگر به ما اشاره نکند → `dangling`: گواهیِ تازه
    نمی‌گیرد و بعد از مهلت سرو نمی‌شود.
  - با تمام‌شدنِ اشتراک یا حذف → `removed`، و گواهی و مسیر پاک می‌شوند.
- **سقفِ Let's Encrypt:** ۵۰ گواهی در ۷ روز برای هر «دامنهٔ ثبت‌شده» و ۵ تأییدِ
  ناموفق در ساعت ([rate limits](https://letsencrypt.org/docs/rate-limits/)). چون
  قبل از گواهی خودمان DNS را می‌سنجیم، تأییدِ ناموفق نمی‌سوزد.
- **ضدِ تصاحب** ([MDN: subdomain takeovers](https://developer.mozilla.org/en-US/docs/Web/Security/Subdomain_takeovers)):
  بدونِ TXT هیچ‌کس دامنهٔ دیگری را نمی‌گیرد؛ یک host فقط مالِ یک instance؛ wildcard
  از مشتری پذیرفته نمی‌شود؛ نام‌های زیرِ دامنه‌های خودِ پلتفرم از مشتری پذیرفته
  نمی‌شوند؛ با رفتنِ مشتری مسیر **اول** پاک می‌شود.

## ۶. گواهیِ زیردامنه‌های پیش‌فرض

یک گواهیِ wildcard برای `*.<BOTS_DOMAIN>` با چالشِ DNS-01 — HTTP-01 و
TLS-ALPN-01 wildcard را پشتیبانی نمی‌کنند
([challenge types](https://letsencrypt.org/docs/challenge-types/)). یک گواهی به‌جای
یکی برای هر ربات، و نامِ ربات‌ها در CT logها پخش نمی‌شود. **نیاز به API
DNS-providerِ پلتفرم دارد** (بخشِ ۱۲).

**از پیاده‌سازی (۲۰۲۶-۱۰-۳۱):**
- گواهیِ wildcard و گواهیِ on-demand دو `certmagic.Config`ِ **جدا** با یک cache و یک
  storageِ مشترک‌اند: CertMagic با تنظیمِ `DNS01Solver` چالش‌های HTTP-01 و
  TLS-ALPN-01 را خاموش می‌کند؛ با یک config، دامنهٔ مشتری هم DNS-01 را روی Cloudflareِ
  ما امتحان می‌کرد، شکست می‌خورد و سهمیهٔ «تأییدِ ناموفق» را می‌سوزاند.
- هیچ نامی زیرِ `BOTS_DOMAIN` هرگز on-demand صادر نمی‌شود و `edge.allow` درباره‌اش
  پرسیده نمی‌شود؛ فقط wildcard آن را می‌پوشاند (`a.b.<BOTS_DOMAIN>` که wildcard
  نمی‌پوشاند، اصلاً سرو نمی‌شود). زیردامنهٔ پیش‌فرض یک سؤالِ مسیر است، نه گواهی.
- CertMagic v0.24.0 (آخرین نسخهٔ سازگار با Go 1.24/1.25؛ v0.25 به Go 1.26 نیاز دارد).

## ۷. جدا بودنِ دامنهٔ ربات‌ها از دامنهٔ پنل

محتوای مشتری روی زیرِ دامنه‌ای که والدش با پنل مشترک است می‌تواند برای والد کوکی
بگذارد. پس `BOTS_DOMAIN` باید **یک دامنهٔ ثبت‌شدهٔ جدا** از دامنهٔ پنل باشد (مثلاً
پنل `panel.example.com`، ربات‌ها `examplebots.com`) — همان کاری که GitHub با
`github.io` می‌کند (بخشِ ۱۲).

## ۸. ربات آدرسِ خودش را از کجا می‌فهمد

- **قرارداد** (`product/v1`) دو متغیرِ تازه می‌گیرد:
  - `PRODUCT_PUBLIC_ADDR=:8082` — اگر محصول سطحِ عمومی دارد، این‌جا گوش می‌دهد.
  - `PRODUCT_PUBLIC_URL` — **آدرسِ اصلی**: دامنهٔ مشتری اگر `active` است، وگرنه
    زیردامنهٔ پیش‌فرض. لینک‌هایی که ربات می‌سازد فقط از این.
- **لینک‌های ذخیره‌شده نمی‌شکنند:** edged همهٔ hostهای یک instance (پیش‌فرض +
  همهٔ دامنه‌های فعال و قبلی‌ای که هنوز `removed` نشده‌اند) را به همان ربات
  می‌رساند. اگر مشتری دامنه‌اش را بردارد، لینک‌های قدیمی روی زیردامنهٔ پیش‌فرض
  کار می‌کنند. `X-Forwarded-Host` برای ساختنِ لینک استفاده نمی‌شود.
- **عوض‌شدنِ آدرسِ اصلی:** فرمانِ تازهٔ `reconfigure` در `agent/v1` (کلیددار،
  idempotent): agentd container را با envِ تازه دوباره می‌سازد؛ `/data` می‌ماند،
  چند ثانیه قطعی. چرا نه «ربات خودش بپرسد»: نقشِ `product` در NATS عمداً به creator
  دسترسی ندارد (`platform-nats` DESIGN §۳)؛ دادنِ آن دسترسی برای یک رشته ارزشش را
  ندارد.

## ۹. جای هر تکه

| تکه | کجا |
|---|---|
| جدولِ `instance_domains` (host یکتا، instance، نوع، توکنِ hash‌شده، وضعیت، زمان‌ها) و slugِ پیش‌فرض | creator (migration تازه) |
| subjectها: `svc.v1.creator.domain.{add,verify,remove,list}` برای مشتری؛ `svc.v1.creator.edge.{route,allow}` برای edged | `creator/v1` |
| بررسیِ DNS (TXT، CNAME/A، هر ۶ ساعت) | حلقهٔ تازه در creator |
| `reconfigure` و `PRODUCT_PUBLIC_*` | `agent/v1`، `product/v1`، agentmanager |
| نقشِ NATSِ `edge` | `platform-nats/roles.go` (فقط publish روی `svc.v1.creator.edge.*`) |
| صفحهٔ «دامنه» در کنسول | panel |
| قانونِ تازهٔ G-xx برای لبه/TLS/دامنه | `rules/00-ECOSYSTEM-RULES.md` (با تأییدِ مالک) |

## ۱۰. چند سرور

ربات‌ها روی سرورهای مختلف‌اند و شبکهٔ dockerِ هر سرور جداست. **فاز ۱: یک edged
روی هر سرور**، و `edge.<BOTS_DOMAIN>` به همهٔ سرورها اشاره می‌کند؛ edged اگر ربات
روی سرورِ خودش نیست، درخواست را به edgedِ سرورِ صاحبش روی **شبکهٔ خصوصیِ بینِ
سرورها** (مثلاً WireGuard) می‌فرستد — پس پیش‌نیازِ چندسرور، همان شبکهٔ خصوصی است.
گواهی‌ها در یک storageِ مشترک تا همهٔ edgedها یکی را استفاده کنند
([Caddy storage](https://caddyserver.com/docs/automatic-https#storage)). تا وقتی یک
سرور داریم، هیچ‌کدامِ این‌ها لازم نیست.

## ۱۱. آزمایش

devstack: edged با یک CAِ محلی به‌جای Let's Encrypt
([Pebble](https://github.com/letsencrypt/pebble) یا issuerِ داخلیِ CertMagic) و یک
DNSِ آزمایشی، تا کلِ مسیر — افزودن، TXT، تأیید، گواهی، درخواست به ربات، عوض‌شدنِ
آدرسِ اصلی و کارکردنِ لینکِ قدیمی — بدونِ اینترنت تست شود.

## ۱۲. تصمیم‌های مالک (۲۰۲۶-۱۰-۳۱)

- DNS-provider دامنهٔ ربات‌ها: **Cloudflare** (DNS-01 با API token محدود به همان zone).
- دامنهٔ ربات‌ها **جدا** از دامنهٔ پنل؛ نامش در پیکربندی (`BOTS_DOMAIN`).
- ترتیب: پیشنهادِ همین سند (۳ پایین).

متنِ پیشنهادِ اولیه:

1. **DNS-provider دامنهٔ ربات‌ها** (مثلاً Cloudflare، ArvanCloud) — برای گواهیِ
   wildcard لازم است.
2. **دامنهٔ جدا برای ربات‌ها** (بخشِ ۷) — نامش.
3. **ترتیبِ کار:** پیشنهاد — اول قرارداد و creator و edged روی یک سرور، بعد پنل،
   بعد چندسرور.

## ۱۳. سرورِ لبهٔ جدا — ۲۰۲۶-۱۲-۲۵ (`SPEC-FLEET.md`؛ جای §۴ و §۱۰ را در production می‌گیرد)

**خواستهٔ مالک:** IPِ سرورِ اصلی پشتِ لبه بماند؛ لبه فقط برای اشتراک (SUB) است.

```
مشتری ─HTTPS─▶ edgenode (لبه: TLS، SUB) ══WireGuard userspace══ edged (اصلی) ─▶ instance
                                          ◀── اصلی وصل می‌شود
```

- **تونل:** [wireguard-go با netstack](https://git.zx2c4.com/wireguard-go/log/tun/netstack?showmsg=1)
  (MIT؛ netstack در [ماژولِ اصلی](https://raw.githubusercontent.com/WireGuard/wireguard-go/master/go.mod)
  است و gVisor را می‌آورد؛ [معرفیِ نویسنده](https://lore.kernel.org/wireguard/YADS8ehdQltHFpum@zx2c4.com/T/)).
  interfaceِ کرنل، NET_ADMIN و قاعدهٔ فایروال لازم نیست و داخلِ تونل فقط پورت‌هایی باز است که دو
  برنامه خودشان گوش می‌دهند (mTLS روی پورتِ عمومی چیزی اضافه نمی‌کرد). هر لبه یک جفت‌کلید دارد؛
  اصلی همیشه dial می‌کند (keepalive ۲۵ ثانیه) و اگر نامِ لبه resolve نشود یا عوض شود دوباره
  می‌پرسد. لاگِ کتابخانه خاموش است چون آدرسِ طرفِ مقابل را دارد.
- **گواهیِ مشترک:** `certmagic.Storage` ([راهنما](https://github.com/caddyserver/certmagic/wiki/Storage-Implementations))
  با قفل، که edged از داخلِ تونل سرو می‌کند؛ چند لبه یک گواهی و یک حسابِ ACME دارند و چالشِ
  HTTP-01/TLS-ALPN-01 روی هر لبه جواب داده می‌شود.
- **ریسکِ پذیرفته‌شده:** هر لبه می‌تواند **همهٔ** گواهی‌ها، کلیدِ خصوصیِ آن‌ها و کلیدِ حسابِ ACME را
  بخواند و بنویسد، و محتوای اشتراک‌هایی را که از آن رد می‌شود ببیند (TLS همان‌جا تمام می‌شود). لبهٔ
  نفوذشده را حذف کنید، گواهی‌ها را دور بریزید و حسابِ ACME را تازه کنید. کلیدِ تونلِ اصلی بیرون
  از ذخیره‌گاهِ مشترک است.
- **مرحلهٔ ۲:** فهرستِ لبه‌ها در creator است (`edge.nodes` هر ۵ ثانیه و با رویداد؛ آخرین فهرست
  در `CERT_DIR/edges.json` برای وقتی creator نیست)، و edged هر ۱۰ ثانیه وضعیت و مصرف را گزارش
  می‌دهد. تغییرِ ذخیره‌گاه لاگ می‌شود و مقدارِ قبلی بیرون از درختِ سروشده می‌ماند (README).
- **دو لایهٔ SUB:** edgenode و edged هر دو فقط فهرست بستهٔ `subonly.go` (اشتراک و پنل وب مشتری `/app/`) را رد می‌کنند؛ creator هم فقط به
  محصولی که صفحهٔ اشتراک دارد (`DOMAIN_PRODUCTS`) آدرس و اجازهٔ گواهی می‌دهد.
- **نشتِ آدرسِ اصلی:** پاسخ‌ها `Server`/`Via`/`Location`ِ داخلی ندارند و خطا متن ندارد. آن‌چه هنوز
  لو می‌دهد: رکوردهای DNS که به سرورِ اصلی اشاره می‌کنند (از جمله زیرِ همین دامنه)، و درخواستِ
  `vpnd` به پنلِ مشتری تا مرحلهٔ ۳.
