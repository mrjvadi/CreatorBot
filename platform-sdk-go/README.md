# platform-sdk-go

کدِ مشترکِ transport برای سرویس‌های اکوسیستم. قواعدش در `rules/21-platform-sdk-go.md`.

این ریپو **تصمیم نمی‌گیرد**. subject می‌سازد، بایت را به struct تبدیل می‌کند و
برعکس، و خطا را به `errors/v1` نگاشت می‌کند. هیچ‌جا نمی‌گوید آیا باید پولی جابه‌جا
شود یا نه (SDK-03).

## `natsx`

اسمش `natsx` است نه `nats`، چون `nats` نامِ پکیجِ `github.com/nats-io/nats.go`
است و در هر فایلی که هر دو را لازم دارد باید یکی alias می‌خورد. این انحراف از
SDK-02 عمدی و ثبت‌شده است.

سه چیزی که این پکیج واقعاً برایشان وجود دارد:

**پاکتِ مشترک.** هر endpointِ request/reply با `errorsv1.Reply[T]` جواب می‌دهد —
نتیجه، یا خطایی با کدِ پایدار. این تعریف در `platform-contracts` است، نه اینجا و
نه در هر سرویس، چون دو structی که در دو ریپو *شبیهِ هم* اند، دو structی هستند که
بالاخره سرِ یک json tag از هم فاصله می‌گیرند.

**تفاوتِ دو خطای transport.** «کسی گوش نمی‌داد» و «جواب نیامد» شبیهِ هم‌اند و
رفتارِ متضاد می‌خواهند:

| خطا | یعنی | کد |
|---|---|---|
| no responders | درخواست قطعاً نرسیده | `unavailable` (retryable) |
| timeout | شاید رسیده و انجام شده، فقط جواب گم شده | `deadline_exceeded` (retryable **نیست**) |

قاطی‌کردنِ این دو همان جایی است که یا یک پرداختِ انجام‌شده دوباره فرستاده می‌شود،
یا پرداختی که اصلاً از ساختمان بیرون نرفته دیگر هرگز تکرار نمی‌شود. تصمیم دربارهٔ
اینکه یک timeout قابلِ تکرار هست یا نه مالِ caller است — فقط او می‌داند کلیدش
derived است یا نه (SDK-05).

**`Flush` بعد از `QueueRespond`.** NATS پیامِ SUB را ناهمگام می‌فرستد. بدونِ
انتظار برای تأییدِ سرور، یک سرویس می‌تواند بالا بیاید، «serving» لاگ کند، و به
اولین درخواست‌ها «no responders» بدهد — که caller درست می‌خواندش به‌عنوانِ «کسی
آنجا نیست» و به سرویسی retry می‌زند که دقیقاً همان‌جاست.

## تست

تست‌ها روی یک `nats-server` واقعی اجرا می‌شوند، چون چیزی که سنجیده می‌شود رفتارِ
broker در حالت‌هایی است که یک fake هرگز تولید نمی‌کند: کسی subscribe نکرده،
responderی که جواب نمی‌دهد، پاسخی که decode نمی‌شود.

```sh
go test ./...        # بدونِ nats-server روی PATH، skip می‌شوند
```

## `botkit`

ابزارِ مشترکِ رباتِ تلگرامیِ بدونِ دیتابیس (walletbot، creatorbot، adsbot): هر
ربات فقط یک front end است و با daemon خودش از طریق NATS حرف می‌زند. روی `tg`
ساخته شده؛ کتابخانهٔ تلگرامِ شخص ثالث ندارد.

| چه | کجا |
|---|---|
| Router: `/command`، callback با prefix، متنِ پیش‌فرض، `Step` برای گفتگو؛ فقط چت private | `router.go` |
| حلقهٔ long-poll: backoff، توقفِ مرتب با cancel، recover از panic هر update، صفِ ترتیبی به‌ازای هر چت و سقفِ goroutine | `bot.go` |
| state گفتگو (`Store`: Redis روی `redisx` یا `MemStore`)، TTL پیش‌فرض ۱۵ دقیقه، `Take` اتمی (GETDEL) | `state.go`، `store.go` |
| توکنِ تأیید: payload سمتِ سرور، فقط 16 نویسه در `callback_data`، یک‌بارمصرف، بسته به کاربر، کلیدِ idempotency پایدار | `token.go` |
| کیبورد inline/reply، `request_users`، `EditOrSend`، `Esc`، `Split` (۴۰۹۶) | `keyboard.go`، `send.go`، `text.go` |
| deep link `t.me/<bot>?start=<payload>` با اعتبارسنجی | `deeplink.go` |
| respect به 429 در مسیر ارسال، limiter به‌ازای کاربر | `send.go`، `limiter.go` |
| خطا برای انسان: جدول reason/code → متنِ فارسی + شناسهٔ پیگیری در لاگ | `humanerr.go` |
| `/healthz` | `health.go` |
| دکمه‌ها و سرصفحه طبق `rules/22-bot-ux.md`: `BtnPrimary/BtnSuccess/BtnDanger` (style)، `CopyBtn(text, value)` (copy_text؛ مقدار خالی یا بیش از ۲۵۶ نویسه → دکمهٔ بی‌ضرر با `CopyNoop`؛ `CopyBtnErr` خطا می‌دهد)، `Back(data)` «↩️ بازگشت»، `Home(data)` «🏠 منوی اصلی»، `Title(icon, text)` → `<b>icon text</b>` (escape‌شده)، `bot.SetCommands(ctx, extra...)` (start/help/cancel + دستورهای ربات) | `keyboard.go`، `text.go`، `commands.go` |
| `botkit/fa`: `Digits`، `Int`، `Amount(minor, decimals, asset)` → `۱٬۲۵۰٫۵ TON`، `AmountCode` (لاتین دقیق برای `<code>`)، `Date/DateTime/ShortDateTime` (شمسی، وقت تهران)، `Relative(t, now)`، `Duration(d)`، `Jalali(gy,gm,gd)`، نقطه‌های وضعیت `Active/Pending/Grace/Stopped/Cancelled(label)` | `fa/` |

```go
rdb, _ := redisx.Open(ctx, os.Getenv("REDIS_URL"), "walletbot")
api, _ := tg.New(os.Getenv("BOT_TOKEN"))
r := botkit.NewRouter().
	Command("start", func(c *botkit.Ctx) error {
		return c.Reply("سلام <b>"+botkit.Esc(c.Message.From.FirstName)+"</b>",
			botkit.NewKb().Row(botkit.Btn("برداشت", "wd:ask")))
	}).
	Callback("wd:ask", func(c *botkit.Ctx) error {
		data, err := c.IssueToken("wd:ok:", "withdraw", map[string]string{"amount": "5"})
		if err != nil {
			return err
		}
		return c.Edit("۵ TON برداشت شود؟", botkit.NewKb().Row(botkit.Btn("تأیید", data)))
	}).
	Callback("wd:ok:", func(c *botkit.Ctx) error {
		red, err := c.RedeemToken() // یک‌بارمصرف، فقط برای همین کاربر
		if err != nil {
			return err // ErrExpired -> «لطفاً از ابتدا شروع کنید»
		}
		// red.Key را به‌عنوان idempotency key به daemon بفرست
		return c.Edit("انجام شد", nil)
	})
bot, _ := botkit.New(botkit.Config{Name: "walletbot", Client: api, Router: r, Store: botkit.NewRedisStore(rdb)})
_ = bot.Run(ctx) // بعد از cancel و پایانِ handlerها برمی‌گردد
```

نکته‌هایی که باید بدانید:

- **Telegram دوباره می‌فرستد.** offset درست مدیریت می‌شود (آخرین id + 1)، ولی بعد
  از restart آخرین batchِ تأییدنشده دوباره می‌آید. هر handlerِ پولی باید با
  `Tokens.Redeem` / `States.Take` (هر دو اتمی و یک‌بارمصرف) محافظت شود و
  `Redemption.Key` را به‌عنوان idempotency key بفرستد. اگر نتیجهٔ فرمان معلوم
  نیست (timeout)، `Tokens.Restore` دکمه را با **همان** کلید برمی‌گرداند.
- توکن به کاربر بسته است: کاربرِ دیگر `ErrWrongUser` می‌گیرد و توکنِ صاحبش مصرف نمی‌شود.
- هر متنِ ارسالی HTML است؛ هر چیزِ کاربرساخته (نام، یادداشت، آدرس) باید `Esc` شود.
- هیچ متنِ داخلیِ خطا به کاربر نمی‌رسد؛ `Humanize` متنِ جدولِ هر ربات + شناسهٔ پیگیری را
  نشان می‌دهد و جزئیات را با همان شناسه لاگ می‌کند.
- اگر صفِ یک چت پر شود (پیش‌فرض ۱۶) updateهای اضافیِ همان چت دور ریخته می‌شود تا یک
  کاربرِ پرتکرار بقیه را متوقف نکند؛ وقتی `MaxWorkers` چتِ همزمان مشغول باشند polling
  منتظر می‌ماند (back-pressure).
- تست‌های Redis از `REDIS_TEST_URL` یا `redis-server` محلی استفاده می‌کنند، وگرنه skip.
