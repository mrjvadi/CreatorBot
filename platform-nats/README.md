# platform-nats

احرازِ هویت و مجوزِ NATS برای پلتفرمِ جدید (فاز A، طرحِ کامل در `DESIGN.md`).

هر نقش (wallet، creator، agent-<سرور>، memberbot، ads، panel، product) یک NKey
دارد و فقط روی subjectهایی که `roles.go` می‌گوید می‌تواند بنویسد یا بخواند.
اتصالِ بدونِ کلید رد می‌شود. `roles.go` تنها منبعِ حقیقت است و از ثابت‌های
`platform-contracts` ساخته شده.

## ساختنِ پیکربندی

```
go run ./cmd/natsauth gen -dir ./nats -servers dev1,dev2        # production
go run ./cmd/natsauth gen -dir ./nats -servers dev1 -dev        # + نقشِ e2e (فقط dev)
```

خروجی در `-dir`:

- `nats.conf` و `auth.conf`: برای nats-server (`nats.conf` فایلِ `auth.conf` را
  include می‌کند). `no_auth_user` ندارد.
- `seeds/<نقش>.seed`: کلیدِ خصوصی، مجوزِ ۰۶۰۰. **هرگز commit نشود.**
- `env/<نقش>.env`: `NATS_NKEY_SEED` و (برای نقش‌هایی که درخواست می‌فرستند)
  `NATS_INBOX_PREFIX`، مجوزِ ۰۶۰۰.

seedهای موجود نگه داشته می‌شوند؛ اجرای دوباره کلیدِ سرویس‌های در حالِ اجرا را
عوض نمی‌کند. ابزار فقط کلیدهای عمومی و مسیرها را چاپ می‌کند.

## افزودنِ سرور

همان دستور را با فهرستِ جدیدِ `-servers` دوباره اجرا کنید، سپس:

```
nats-server --signal reload
```

و `env/agent-<سرور>.env` را روی همان سرور بگذارید.

## هر فایلِ env کجا می‌رود

| فایل | سرویس |
|---|---|
| `wallet.env`، `creator.env`، `memberbot.env`، `ads.env`، `panel.env` | همان سرویس |
| `monitor.env` | monitord |
| `emojisearch.env` | emojisearchd |
| `nilops.env` | nilopsd |
| `nilagent.env` | nilagentd (فقط وقتی مدیریت روشن است) |
| `agent-<id>.env` | agentd روی سرورِ `<id>` |
| `product.env` | `ENV_DIR/base.env` در agentmanager (به همهٔ محصول‌ها می‌رسد) |

نقش `nilagent` دو subject مدیریت دارد (`svc.v1.nilops.run` و `.confirm`) و subject توکن ربات خودش (`svc.v1.pbot.nil.token`) و `nilops` تنها جواب‌دهندهٔ آن‌هاست؛ دسترسی nilops به creator و monitor دقیقاً همان فهرستِ `roles_nilops.go` است.

نقش `product` همچنین روی `svc.v1.link.*.*` (گفت‌وگوی ربات‌های یک مشتری، `link/v1`) هم publish می‌کند و هم فقط در queue `link` subscribe و جواب می‌دهد. این مجوز محصول‌ها را از هم جدا نمی‌کند؛ HMACِ هر پیام جدا می‌کند (DESIGN §۴).

نقش `panel` علاوه بر پرسیدن، `svc.v1.panel.keys.resolve` را (queue `panel`) جواب می‌دهد و نقش `product` فقط همین یک subject را برای کلیدهای سرویس ({{currency.bitcoin}}) می‌پرسد.
| `e2e.env` | فقط devstack/آزمون |

نقش `emojisearch` فقط `svc.v1.emoji.search` را (queue `emojisearch`) جواب می‌دهد و فقط `svc.v1.tgagent.call` می‌پرسد؛ `product` همین subject جست‌وجو را می‌پرسد.

سرویس‌ها با `natsx.Connect(..., natsx.WithEnvAuth())` این متغیرها را می‌خوانند.
seedِ بدشکل یا هم‌زمان‌بودنِ `NATS_NKEY_SEED` و `NATS_NKEY_SEED_FILE` سرویس را بالا
نمی‌آورد.

## آزمون

آزمون‌های سرورِ واقعی به `nats-server` روی PATH نیاز دارند (وگرنه skip می‌شوند):

```
go test -race -count=1 ./...
```

`svc.v1.pbot.<bot>.token`: توکن رمزشدهٔ ربات‌های خود پلتفرم. فقط سرویس‌هایی که در `pbotv1.TokenServices(bot)` آمده‌اند می‌پرسند و فقط `platformbots` جواب می‌دهد (`roles_tokens_test.go`).
