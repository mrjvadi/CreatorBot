# panel — hubِ پنلِ وب

یک درِ عمومی برای تنظیماتِ همهٔ محصول‌های اجاره‌ای. ادمین با تلگرام وارد
می‌شود، ربات‌هایش را می‌بیند، و روی هرکدام که بزند به پنلِ خودِ آن محصول می‌رود
— بدونِ اینکه محصول به اینترنت وصل باشد یا hub بداند تنظیماتِ آن محصول چه
شکلی است.

```
panel/
├── go.mod                    # platform-contracts + platform-sdk-go
├── internal/
│   ├── auth/       # تأییدِ Login Widgetِ تلگرام (HMAC روی توکنِ ربات)
│   ├── session/    # کوکیِ امضاشده، ۱۲ ساعته، بدونِ حالتِ سمتِ سرور
│   ├── directory/  # کدام ربات مالِ کیست و آدرسِ داخلی‌اش (فعلاً فایلِ JSON)
│   └── hub/        # API + پراکسی + اپِ ساخته‌شده (dist/، embed)
├── web/            # اپِ hub: React + TypeScript (Vite)
├── cmd/paneld/
├── Dockerfile
└── directory.example.json
```

## چطور کار می‌کند

```
مرورگر ──HTTPS──▶ paneld ──HTTP داخلی──▶ uploaderd:8081  (PRODUCT_ADMIN_ADDR)
                    │  X-Panel-Identity: <امضای ed25519: instance, user, expiry>
                    │  X-Panel-Prefix:   /bots/<instance>
                    └─ کوکی برداشته می‌شود؛ هر X-Panel-* که مرورگر فرستاده دور ریخته می‌شود
```

1. **ورود.** `/login` ویجتِ تلگرام را نشان می‌دهد که به رباتِ hub
   (`HUB_BOT_USERNAME`) گره خورده. تلگرام کاربر را با فیلدهای امضاشده به
   `/auth/telegram` برمی‌گرداند؛ `auth.Verify` امضا و تازگیِ `auth_date` را
   چک می‌کند و `session` یک کوکیِ HMACشده می‌دهد (HttpOnly، Secure، Lax).
   **ورودِ جایگزین (لینکِ یک‌بارمصرف).** اگر ویجتِ تلگرام در مرورگرِ کاربر کار
   نکرد، `/login` دکمهٔ `t.me/<ربات>?start=login` را نشان می‌دهد
   (`GET /api/config` فیلدهای `login_link: true` و `hub_bot_username` را
   می‌دهد). رباتِ hub در چتِ خصوصی به `/start login` یا `/login` با دکمهٔ
   «ورود به پنل» جواب می‌دهد که به `PUBLIC_URL/auth/link?t=<توکن>` می‌رود.
   `/auth/link` همان کوکیِ ویجت را می‌دهد و به `/` (یا `next` امن) می‌رود؛
   خطا همیشه `/login?error=` است با یکی از `link_invalid`، `link_expired`،
   `link_used`. توکن: `base64url(uid|exp|nonce) . base64url(HMAC)`؛ کلیدِ MAC با
   HKDF و برچسبِ جدا از `SESSION_SECRET` ساخته می‌شود (هرگز خودِ کلیدِ کوکی
   نیست). ‏`HUB_BOT_POLL=true` پولینگ را روشن می‌کند (پیش‌فرض خاموش)؛ فقط
   **یک** replica اجازهٔ پولِ یک توکنِ ربات را دارد (مثلِ `POLL_UPDATES`ِ
   memberbot) و لینک هم فقط وقتی کار می‌کند که پولینگ روشن باشد.
   ‏`LOGIN_LINK_TTL` (پیش‌فرض `5m`، بین `30s` و `1h`) عمرِ لینک است. حداکثر ۵
   لینک در دقیقه برای هر کاربر. نکاتِ امنیتی: لینک به آیدیِ تلگرامی بسته است که
   تلگرام در چتِ خصوصی تضمین می‌کند؛ فقط به همان چت فرستاده می‌شود؛ گروه‌ها
   نادیده گرفته می‌شوند؛ توکن و لینک هرگز لاگ نمی‌شوند؛ پاسخِ `/auth/link`
   `Referrer-Policy: no-referrer` و `no-store` دارد. «یک‌بارمصرف» در حافظهٔ هر
   فرایند نگه داشته می‌شود (Redis نیست)؛ با چند replica یک لینک در ۵ دقیقه
   حداکثر یک بار به‌ازای هر replica کار می‌کند، که پذیرفتنی است.
2. **فهرست.** `/api/bots` از `directory` می‌پرسد این کاربر ادمینِ کدام
   instanceهاست. آدرسِ داخلیِ ربات هرگز به مرورگر نمی‌رسد.
3. **پراکسی.** `/bots/<instance>/…` فقط برای کاربرِ واردشده‌ای که directory
   برای آن instance فهرست کرده، به `admin_url` همان instance می‌رود، با توکنِ
   `panel/v1` که همان لحظه با کلیدِ خصوصیِ پلتفرم امضا شده (۶۰ ثانیه عمر،
   به instance بسته). محصول با کلیدِ عمومی (`PRODUCT_PLATFORM_KEY`) آن را
   می‌سنجد و بعد خودش تصمیم می‌گیرد کاربر N ادمینش هست یا نه.
4. **پرش.** `/go/<instance>` هدفِ دستورِ `/panel` در ربات است: مستقیم به آن
   ربات، از مسیرِ ورود اگر لازم باشد. لینک است، نه ورود — لو رفتنش هیچ‌کس را
   وارد نمی‌کند (G-31).

سه چیزی که پراکسی باید درست انجام دهد و تست دارد: هدرِ هویت هر بار تازه ساخته
می‌شود و هر `X-Panel-*` که از مرورگر آمده اول دور ریخته می‌شود؛ توکن فقط برای
کسی ساخته می‌شود که directory برای آن instance فهرست کرده؛ درخواست‌های
تغییردهنده باید `Origin` (یا `Referer`) همین سایت را داشته باشند.

مرورگرِ واردنشده اگر صفحه بخواهد به `/login?next=…` می‌رود؛ اگر `fetch` باشد
(اپِ محصول که سشنش تمام شده) `401` با JSON می‌گیرد، چون redirect‌کردنِ یک
fetch به صفحهٔ HTML خطای parse است، نه ورود.

## اپ‌ها

hub اپِ خودش را دارد (`web/`): ورود، و کنسولِ مشتری (ربات‌های من با
@username و سلامت، ساختِ ربات در چهار قدم: محصول → پلن → توکنِ BotFather →
تأیید، جزئیاتِ ربات با تمدید و دکمه‌های پلتفرم، کیف پول و درخواستِ شارژ،
خریدها) و پنلِ اپراتور برای `PLATFORM_ADMINS` (نمای کلی، instanceها با
تنظیمِ تعدادِ دکمه‌های پلتفرم، خریدها، سرورها، تأییدِ شارژ). دو زبان
(فارسی پیش‌فرض، انگلیسی)، روشن/تاریک، موبایل و دسکتاپ. صفحه‌ها hash route
هستند؛ پنلِ هر محصول لینکِ عادیِ `/bots/<instance>/` است. اپِ هر محصول
مالِ خودِ محصول است و از پراکسی دست‌نخورده رد می‌شود؛ hub هیچ HTMLی را
بازنویسی نمی‌کند. برای اینکه این کار کند، اپِ محصول باید با URLهای نسبی ساخته
شده باشد (Vite: `base: './'`) و مسیریابی‌اش hash باشد — آن‌وقت زیرِ هر prefixی
کار می‌کند بدونِ اینکه از prefix خبر داشته باشد. `X-Panel-Prefix` هست اگر
محصولی روزی لازمش داشت؛ آپلودر لازم ندارد.

هر دو اپ با `npm run build` به `internal/<pkg>/dist/` می‌روند و `go:embed`
می‌شوند. `Dockerfile` مرحلهٔ node را خودش دارد؛ `go build` بدونِ node هم کار
می‌کند چون `dist/` در ریپو هست (و باید بعد از هر تغییرِ اپ دوباره ساخته شود).

## اجرا

| متغیر | چیست |
|---|---|
| `LISTEN_ADDR` | پیش‌فرض `:8090` |
| `PUBLIC_URL` | آدرسِ عمومی، مثلاً `https://panel.example.com`؛ همین باید در BotFather با `/setdomain` برای رباتِ hub ثبت شود |
| `HUB_BOT_TOKEN` / `HUB_BOT_USERNAME` | رباتِ hub؛ فقط هویتش را به ویجت قرض می‌دهد |
| `PLATFORM_PRIVATE_KEY` | seedِ ۳۲ بایتیِ ed25519، hex. نیمهٔ عمومی‌اش همان `PRODUCT_PLATFORM_KEY` محصول‌هاست |
| `SESSION_SECRET` | دست‌کم ۳۲ بایت. عوض شود، همه از سیستم بیرون می‌افتند (که همان راهِ خروجِ اضطراری است) |
| `NATS_URL` | با آن، فهرستِ ربات‌ها از creator می‌آید و کنسول روشن است؛ بدونِ آن hub فقط پراکسیِ روی فایل است |
| `NATS_NKEY_SEED` | seedِ NKeyِ نقشِ این سرویس (`SU…`)؛ **secret**، هرگز لاگ یا commit نشود. seedِ بدشکل = سرویس بالا نمی‌آید |
| `NATS_NKEY_SEED_FILE` | به‌جای seed: مسیرِ فایلی که seed در آن است (فقط یکی از این دو) |
| `NATS_INBOX_PREFIX` | پیشوندِ پاسخ‌های این نقش، مثلاً `_INBOX.<نقش>`؛ `platform-nats/cmd/natsauth` همراهِ seed می‌نویسد |
| `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)`, `SERVICE_ID` (`panel`) | کلیدِ hub برای creator و ولت (`platform-sdk-go/servicekey`) |
| `PLATFORM_ADMINS` | شناسه‌های تلگرامیِ اپراتورها، با کاما؛ فقط این‌ها `/api/admin/*` را می‌بینند |
| `TG_ACCOUNTS_OWNERS` | شناسه‌های تلگرامیِ **مالکانِ حساب‌های تلگرام**، با کاما (اختیاری). صفحهٔ «حساب‌های تلگرام» (`tgagentd`) یک هویتِ کاملِ تلگرام است، پس سخت‌گیرانه‌تر از بقیهٔ صفحه‌های اپراتور است: فقط کسی که **هم** در این فهرست **هم** در `PLATFORM_ADMINS` باشد به مسیرها و ورودیِ منو می‌رسد (هر شناسه‌ای که در `PLATFORM_ADMINS` نباشد، `paneld` بالا نمی‌آید). **خالی = قابلیت برای همه خاموش** (`501` و بدونِ ورودیِ منو). |
| `PANEL_REFUND_ADMINS` | شناسه‌های کسانی که می‌توانند برگشت پول بزنند، با کاما؛ هر شناسه باید در `PLATFORM_ADMINS` هم باشد. **خالی = هیچ‌کس** |
| `TELEGRAM_API_URL` | فقط برای تست؛ پیش‌فرض `https://api.telegram.org` (بررسیِ توکنِ رباتِ جدید با `getMe`) |
| `DIRECTORY_FILE` | فقط بدونِ `NATS_URL`: JSON مثلِ `directory.example.json`، برای توسعه |

ساختنِ کلید:

```sh
openssl rand -hex 32        # PLATFORM_PRIVATE_KEY
```

کلیدِ عمومی از همین seed مشتق می‌شود و `paneld -pubkey` (با همان
`PLATFORM_PRIVATE_KEY` در محیط) آن را به شکلی چاپ می‌کند که محصول‌ها در
`PRODUCT_PLATFORM_KEY` می‌خواهند: ۳۲ بایت hex.

`PUBLIC_URL` با `https://` کوکی را Secure می‌کند؛ با `http://` (فقط توسعه)
نمی‌کند.

## API کنسول (`/api`, همه با سشن)

| مسیر | چه می‌کند |
|---|---|
| `GET /api/me` | `{telegram_id, admin, console}` |
| `GET /api/catalog` | ویترین از creator |
| `GET /api/instances`, `GET /api/instances/{id}` | ربات‌های من؛ `admin_url` هرگز به مرورگر نمی‌رسد، به‌جایش `panel` (مسیرِ پراکسی) و `ready` |
| `POST /api/instances` | `{plan, title, bot_token, key}` — توکن با `getMe` بررسی می‌شود، یوزرنیم از آن درمی‌آید، و توکن داخلِ `settings` مهروموم به creator می‌رود؛ نه لاگ می‌شود نه برمی‌گردد |
| `POST /api/instances/{id}/renew` | `{key}` |
| `GET /api/purchases`, `GET /api/wallet`, `POST /api/wallet/topup` | خریدها، موجودی + شارژها، درخواستِ شارژ |
| `GET /api/admin/{stats,instances,purchases,servers,topups}`, `POST /api/admin/topups/{id}`, `POST /api/admin/instances/{id}/slots` | فقط `PLATFORM_ADMINS` |
| `GET /api/instances/{id}/ads`, `POST /api/instances/{id}/category`, `GET /api/instances/{id}/settlements`, `GET /api/ads/categories` | درآمد و دستهٔ رباتِ خودم (سرویسِ ads) |
| `GET/POST /api/bots/{id}/domains`, `POST /api/bots/{id}/domains/{host}/verify`, `DELETE /api/bots/{id}/domains/{host}` | دامنهٔ دلخواهِ ربات (فقط مالکِ ربات): فهرست، افزودن `{host}`، بررسیِ دوباره، حذف. خطاها `reason`ِ پایدار دارند: `domains_disabled`، `invalid_host`، `host_not_allowed`، `host_taken`، `already_added`، `domain_limit`، `default_not_removable`، `unknown_host`؛ هر دلیلِ دیگر به جملهٔ کلی تبدیل می‌شود |
| `GET /api/admin/withdrawals?status=&limit=&before=`, `GET /api/admin/withdrawals/{totals,counts}`, `POST /api/admin/withdrawals/{id}/claim`, `POST /api/admin/withdrawals/{id}/decide` `{decision: approve\|reject, tx_hash, reason}`, `GET /api/admin/users/{telegram_id}/statement` | برداشت‌های TON (فقط `PLATFORM_ADMINS`؛ سرویسِ wallet، رجوع `wallet/WITHDRAW.md`). ترتیبِ کار: شروع پرداخت (claim) ← ارسالِ دستی ← ثبتِ هش (approve)؛ approve از ردیفِ claimنشده با `not_claimed` رد می‌شود. `claimed_by`/`decided_by` همیشه از سشن است (`user:<id>`) و کلیدِ idempotency را خودِ hub از `action+id+operator` می‌سازد (`panel:wd:<claim\|approve\|reject>:<id>:<operator>`)، نه از بدنه. بدونِ wallet روی Console پاسخ `501` است. `counts` برای تب‌ها (rejected/cancelled از یک صفحهٔ ۱۰۰تایی، «N+» اگر بیشتر). |
| `GET /api/instances/{id}/token`, `POST /api/instances/{id}/token` `{token, key}` | «تعویض ربات»: صاحبِ ربات آن را روی توکنِ تلگرامِ دیگری اجرا می‌کند (instance، کاربر و فایل‌ها می‌مانند). فقط سشن، same-origin. hub پیش از ارسال با `getMe` توکن را می‌سنجد و `username` را به creator می‌دهد؛ توکن هرگز لاگ/echo نمی‌شود (پیامِ خطای creator هم از آن پاک می‌شود). creator: `svc.v1.creator.instance.token[.set]` (فقط نقشِ panel، نه creatorbot). پیش‌بررسی (چند فایل می‌ماند/از بین می‌رود، ادمین‌بودنِ ربات جدید) را خودِ instance جواب می‌دهد: `POST /bots/<id>/api/botswap/preflight` (فقط owner). صفحه: دکمهٔ «تعویض ربات» در `Bot.tsx` → `pages/BotSwap.tsx`. |
| `GET /api/admin/versions`, `POST /api/admin/versions/prepare` `{product, version}`, `GET /api/admin/rollouts?product=&state=&kind=&instance=`, `GET /api/admin/rollouts/{id}?item_state=`, `POST /api/admin/rollouts` `{product, from_version?, to_version, batch_size (۱..۵۰، پیش‌فرض ۱), include_grace, intent}`, `POST /api/admin/rollouts/{id}/{pause,resume,abort}` `{note?}`, `POST /api/admin/instances/{id}/upgrade` `{to_version, allow_downgrade?, intent}`, `POST /api/admin/instances/{id}/rollback` `{intent}` | به‌روزرسانیِ نسخهٔ instanceها (فقط `PLATFORM_ADMINS`؛ ده subjectِ ادمینِ creator، رجوع `agentmanager/UPGRADE.md` و `creator/v1/rollout.go`؛ صفحهٔ `#/admin/versions`، طراحی در `design-system/.../pages/operator-versions.md`). اپراتور (`By`) همیشه از سشن است، نه از بدنه. کلیدِ idempotency را hub از `عملیات + اپراتور + هشِ درخواست + intent` می‌سازد (`panel:ver:<start\|upgrade\|rollback>:<operator>:<hash>:<intent>`): `intent` یک nonce است که صفحه هنگام بازشدنِ هر دیالوگ می‌سازد؛ دابل‌کلیک/retry همان rollout را برمی‌گرداند و دیالوگِ تازه intentِ تازه است (تلاش دوباره برای یک instanceِ ناموفق). `prepare` بدونِ nonce (اجرای دوباره بی‌اثر است). pause/resume/abort با state ایدمپوتنت‌اند. دلیل‌های رد (`reason`) پایدارند و UI هرکدام را به جملهٔ فارسی می‌برد؛ بدونِ `VersionAdmin` روی Console پاسخ `501`. نسخهٔ مشتری (`GET /api/instances*`) فقط `version`/`plan_version`/`upgrade.{state,target,kind}` دارد؛ `reason`/`phase`/`rollout` حذف می‌شوند. |
| `/api/admin/ads/{stats,campaigns,categories,settings,settlements,settle}`, `POST /api/admin/instances/{id}/category` | مدیریتِ تبلیغات، فقط `PLATFORM_ADMINS` |
| `GET /api/admin/tg-accounts`, `GET …/{name}`, `POST …/{name}/test`, `POST …/{name}/remove` `{confirm, local_only}`, `GET\|POST …/{name}/policy`, `GET …/{name}/audit?limit=&offset=`, `POST …/login/{start,phone,code,password,qr,cancel}` | حساب‌های کاربریِ تلگرام (سرویس `tgagentd`، subjectهای `svc.v1.tgagent.admin.*`)؛ فقط `TG_ACCOUNTS_OWNERS` (و عضوِ `PLATFORM_ADMINS`)، وگرنه `403`؛ با فهرستِ خالی `501`. `actor` همیشه شناسهٔ سشن است، نه بدنه. رازها (`api_hash`، شماره، کد، رمزِ دومرحله‌ای) فقط در بدنهٔ POST می‌آیند، به subject پاس داده می‌شوند و هیچ‌جا ذخیره/لاگ/بازتاب نمی‌شوند (هیچ لاگِ درخواستی در hub نیست؛ اضافه‌کردنش باید بدنه‌ها را کنار بگذارد). مرحله‌های ورود به‌ازای هر سشن rate-limit دارند (۸/دقیقه برای start، ۱۰/دقیقه برای phone/code/password، ۶۰/دقیقه برای qr/cancel) و `429` با `Retry-After` می‌دهند. خطای قابل‌اصلاحِ یک مرحله (`error{reason,message,retry_after_seconds,fatal}`) با `200` برمی‌گردد. |
| `GET /api/admin/tg-tags`, `POST …/save` `{id?, version, name, policy{write_allow,callers,max_new_recipients_per_day,flood_wait_cap_seconds}, groups[{chat_id,title,inviter}]}`, `POST …/{id}/delete` `{version}`, `POST …/accounts` `{accounts[],add[],remove[]}` (تغییر گروهیِ تگ‌ها)، `POST …/{id}/retry` `{chat_id?,account?}` | تگ‌های حساب‌های تلگرام (سیاست و گروه‌های مشترک؛ `tgagent/TAGS.md`). **دقیقاً همان حفاظتِ `tg-accounts`**: فقط `TG_ACCOUNTS_OWNERS` (و عضوِ `PLATFORM_ADMINS`)، وگرنه `403`؛ با فهرستِ خالی یا کنسولِ بدونِ تگ `501`؛ نوشتن‌ها same-origin؛ `actor` همیشه شناسهٔ سشن است. `version` قفلِ خوش‌بینانه است (`409` با `reason: version_conflict` اگر کسِ دیگری تگ را عوض کرده). `GET` برای هر تگ: سیاست، گروه‌ها، نامِ حساب‌ها و وضعیتِ عضویتِ هر (گروه، حساب): `joined` / `queued` / `failed` / `inviter` با `reason` پایدار. ورودِ حساب (`POST /api/admin/tg-accounts/login/start`) فیلدِ اختیاریِ `tags: [tagId…]` می‌گیرد. |

### آدرس و دامنه (صفحهٔ ربات)

بخشِ «آدرس و دامنه» در جزئیاتِ ربات: آدرسِ اصلی (`public_url`) و پیش‌فرض با دکمهٔ کپی،
فهرستِ دامنه‌های دلخواه با وضعیت (معلق، تأییدشده، فعال، قطع‌شده)، جدولِ رکوردهای
TXT و CNAME با کپی برای هر مقدار، «بررسیِ دوباره»، حذف با تأیید، و فرمِ افزودن. همهٔ
تصمیم‌ها با creator است؛ پیام‌ها از کدِ `Failure` (مثل `txt_missing`) به فارسی/انگلیسی
ترجمه می‌شوند. creator برای دامنهٔ ریشه (apex) رکوردِ A نمی‌دهد، پس UI فقط یادداشتِ
ALIAS/ANAME نشان می‌دهد. اگر دامنه‌ها خاموش باشند فرم نشان داده نمی‌شود.

خطاها با `code` و `reason`ِ پایدارِ creator برمی‌گردند (`insufficient_funds`،
`purchase_in_flight`، `bad_token`، …) تا اپ جملهٔ درست را نشان دهد. هر POST
باید هم‌مبدأ باشد.

## چیزهایی که هنوز نیست

- **درگاهِ پرداخت.** شارژ فعلاً «درخواست + تأییدِ اپراتور» است؛ موجودی
  آزمایشی است و پولِ واقعی نیست.
- **بیرون‌انداختنِ ادمینِ حذف‌شده پیش از انقضای کوکی.** فعلاً کوکی تا ۱۲ ساعت
  معتبر است، ولی محصول خودش جدولِ ادمین را چک می‌کند، پس ادمینِ حذف‌شده فقط
  فهرست را می‌بیند، نه پنل را.
- **بیش از یک محصول.** هیچ‌چیزِ hub به آپلودر بسته نیست؛ محصولِ بعدی فقط
  `PRODUCT_ADMIN_ADDR` و تأییدِ `panel/v1` لازم دارد.

## تست

```sh
go test ./...
cd web && npm ci && npm run build
```

تست‌های `hub` با یک upstreamِ echo کار می‌کنند و امضای توکن را با کلیدِ
عمومی می‌سنجند؛ هیچ‌کدام شبکه یا تلگرام نمی‌خواهند.

## Panel password and creatorbot sign-in

Set `PANEL_AUTH_REDIS_URL` on both `paneld` and `creatorbot` to connect to
the same **persistent, non-evicting** Redis-compatible datastore and logical
database. Use a private, authenticated connection (TLS if it crosses hosts).
Use a dedicated datastore or restrict each service's Redis access to the
keys it needs under `panel-auth:`. Creatorbot needs write access to
`link:*` and `issue:*` within that namespace. Keep password records
(`panel-auth:password:*`) accessible only to paneld and credential-store
operators. Preserve them in backups. Configure Redis persistence and
replication for credential durability, since losing password keys disables
password access and losing deletion state can make a still-valid link
redeemable again. The option is disabled when the URL is unset.

Set `PUBLIC_URL` and creatorbot's `PANEL_URL` to the same HTTPS origin.
Set `CREATOR_BOT_USERNAME` on paneld to the creatorbot's public username.

- **One-time sign-in.** In a private creatorbot chat, choose `/panel_login`,
  open the link, then select **Sign in** on the panel. The page consumes the
  link only on confirmation. The panel session uses the Telegram sender ID.
- **Set or change password.** In the same chat, choose `/panel_password`,
  open the link, and confirm a panel password of at least 15 characters and
  at most 1024 UTF-8 bytes. The link authorizes exactly the sender's
  Telegram ID. Sign in with the numeric ID shown in the bot reply and the
  new panel password. A new enrollment replaces an existing password.
  Previously issued panel cookies retain their existing expiration.
- **Other Telegram sign-in methods.** The Telegram Login Widget and the
  optional hub-bot link continue to work.

Both creatorbot links are 256-bit random bearer credentials. Their
SHA-256 digests are namespaced by purpose, expire in five minutes, and are
redeemed with atomic Redis `GETDEL`. The browser submits the credential in a
same-origin POST after removing the URL fragment from history. Passwords
remain in the panel flow and are stored as salted Argon2id hashes (19 MiB,
two iterations, one lane). Keep authentication request bodies out of
proxy and application logs.

Creatorbot issues at most five links per Telegram ID per minute. Paneld
allows ten password attempts per ID per five minutes, and caps each auth
endpoint at 60 requests per minute per immediate peer and 240 per minute
across the Redis namespace. Requests behind one proxy share that peer
budget. Apply per-client throttling at the edge for proxied traffic.
Paneld also allows at most four concurrent password hashes per process.

To exercise link expiry, concurrent redemption, enrollment, password
replacement, session identity and throttling against Redis, set
`PANEL_AUTH_TEST_REDIS_URL` to an isolated local Redis database and run
`go test ./internal/hub -run TestCreatorAuthentication -count=1`. Rebuild
the embedded login page with `cd web && npm run build`.

References: [OWASP Password Storage](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html),
[OWASP Authentication](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html),
[OWASP Forgot Password](https://cheatsheetseries.owasp.org/cheatsheets/Forgot_Password_Cheat_Sheet.html).

### Platform admin users

The Users page is available to `PLATFORM_ADMINS`. Search matches the Telegram
ID. The list includes Telegram users with a creator purchase, subscription, or
top-up record. Opening a bot account or wallet without creating any of those
records does not add a directory entry.

| Method and path | Behavior |
|---|---|
| `GET /api/admin/users?q=&limit=&offset=` | Lists registered customer activity with stable pagination and first/last activity dates. |
| `GET /api/admin/users/{telegram_id}` | Returns the user's bot subscriptions and wallet balances. The detail remains available when wallet is unreachable. |
| `POST /api/admin/users/{telegram_id}/credit` | Accepts `amount_ton` as a decimal string, `reason`, and an intent `key`. Creator audits the intent and credits the wallet via the existing treasury transfer. Retry an uncertain outcome with the same key and payload. |
| `POST /api/admin/users/{telegram_id}/bots/{instance}/panel` | Accepts a `reason`. Grants an allowlisted operator's current login 10 minutes of read-only access to that specific customer's bot panel. |

Set `USER_PANEL_OPERATORS` to a comma-separated subset of `PLATFORM_ADMINS`.
An empty list disables operator panel access. The hub checks the allowlist and
the session-bound grant on every delegated request. Creator checks current
ownership and panel availability, and records the operator, customer, bot,
reason, and grant timestamps before the hub can open the panel. The hub
uses the existing product identity check under the customer's identity for
the permitted reads. Panel mutations and protocol upgrades require the
normal customer access path.

The feature uses creator migration `0019_admin_users.sql` and the creator
admin subjects added to the generated NATS permissions.

### Public bot id and one-time entry links

A bot's internal id (`inst:pur_…`) is never shown to a customer. Creator gives
every instance a random `public_id` uuid (migration 0024); the customer's
browser, page URLs, `/bots/<uuid>/` and the customer `/api/` use only that.
`internal/hub/publicid.go` is the whole translation (requests: uuid → internal
for the person's own bots; responses: internal → uuid, unknown ones blanked;
`/api/admin/` is untouched). The signed panel identity still carries the
internal id; `X-Panel-Prefix` is the public path. Old `/bots/inst:…/` and
`/go/inst:…` navigations redirect (302, GET/HEAD) to the uuid form for the
owner; other requests under the old prefix keep working.

With the panel-auth Redis configured, a bot's page offers «کپی لینک ورود»:
`POST /api/instances/<uuid>/entry-link` stores `sha256(token)` →
`<telegram id>:<uuid>` for 10 minutes and returns
`<PUBLIC_URL>/enter/<uuid>#<token>`. The app posts the token to
`POST /auth/enter`; the hub spends it (single use), re-checks ownership and
sets `panel_bot_entry` (HttpOnly, Secure, Lax, Path=`/bots/<uuid>/`, 12 h,
a separate MAC purpose) which the proxy accepts for that bot only, still
re-checking ownership on every request. It is not a login: `/api/*` and other
bots refuse it. The creator bot's «🌐 تنظیمات در پنل وب» button mints the same
record (`link:enter:<sha256>`).

## AI service (aigate)

Operator page `#/admin/ai` (prices, TON rate, ceiling, models, use by customer) and an «AI» tab on
the bot page (switch, price, daily limit, cost). The panel stores nothing and does no money
arithmetic. The tab shows only for products in `hub.defaultAIProducts` (`internal/hub/ai.go`): a
product is added there when its bot has `PUT /api/ai-key` (the shop bot, step A3). While aigate is
not running every AI screen says «هوش مصنوعی هنوز فعال نشده» and nothing else changes.

## baseProg and panel API environment (paneld)

| Name | Meaning |
|---|---|
| `BASEPROG_ADMIN_URL` | optional HTTPS URL of the baseProg admin service, without user info; empty disables that integration |
| `BASEPROG_NATS_URL` | optional NATS URL used only for baseProg service discovery; empty disables discovery |
| `BASEPROG_NATS_CREDS` | optional path to the NATS credentials file for `BASEPROG_NATS_URL` |
| `PANEL_API_BASE_URL` | optional HTTPS base URL of the panel API, without user info or query; empty keeps the same-origin default |
