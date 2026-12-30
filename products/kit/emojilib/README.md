# emojilib — کتابخانهٔ ایموجی پرمیوم هر ربات

بخش C از `platformbots/SPEC-TOKENS-HELPER-EMOJI.md`. یک کد برای همهٔ ربات‌ها؛ صفحهٔ
انتخابگر در `products/webkit/src/emoji` است.

## آنچه می‌کند

- ایموجی سفارشی پیام‌های **ادمین** ربات را یک بار ذخیره می‌کند (`Library.Keeps`).
- با لینک `t.me/addemoji/<نام>` کل مجموعه را می‌افزاید.
- جست‌وجو از راه سرویس `emojisearch` (فقط اگر مالک اجازه داده باشد).
- تصویرها را با توکن خود ربات می‌گیرد و با سقف نوع و اندازه سرو می‌کند.
- کلید `features.EmojiLibraryKey`؛ خاموش که باشد ذخیره‌شده‌ها دیده و حذف می‌شوند.

## حقیقت‌های تلگرام

- [Bot API](https://core.telegram.org/bots/api): ایموجی سفارشی در متن و `icon_custom_emoji_id`
  فقط برای رباتی که نام کاربری Fragment خریده، یا در پیام مستقیم ربات به خصوصی، گروه و
  سوپرگروه وقتی مالک ربات Telegram Premium دارد. انتخابگر همین را همان‌جا می‌گوید.
- [Custom emoji](https://core.telegram.org/api/custom-emoji): هر entity دقیقاً یک ایموجی
  معمولی را می‌پوشاند؛ offsetها UTF-16 اند (`Compose`).
- [Stickers](https://core.telegram.org/stickers): webp/png ۱۰۰×۱۰۰، webm تا ۲۵۶ کیلوبایت، tgs تا ۶۴.
- [messages.searchCustomEmoji](https://core.telegram.org/method/messages.searchCustomEmoji):
  فقط حساب کاربری؛ برای همین سرویس `emojisearch`.

## سوارکردن در یک محصول

۱. مهاجرت تازه با متن `schema.sql` (به‌جای `CURRENT_INSTANCE` و `APP_ROLE`) و آزمون
   `emojilib.AssertSchema`.

۲. به‌جای `run.CustomEmoji(client, switches, log)`:

```go
emojis, err := run.EmojiLibrary(run.Emoji{Client: client, Token: token, Pool: st.Pool(), Bus: bus,
	Instance: p.Inst.InstanceID, Switches: switches, Log: p.Log})
```

۳. `custom, library := features.Emoji(<GroupMsg محصول>)` در فهرست قابلیت‌ها، و
   `Emoji: func(ctx) bool { return switches.On(ctx, features.EmojiLibraryKey) }` هم در
   `botcopy.Options` و هم در `bottext.Options` (بدون دومی دکمهٔ انتخابگر دیده نمی‌شود).

۴. ربات: پس از تأیید ادمین بودن فرستنده `emojis.Keeps(ctx, bot, lang, msg)` (خودش جواب می‌دهد).

۵. پنل: `emojis.Routes(mux, emojilib.Access{Can, Actor, Places})` و مسیرهای آن در آزمون پوشش.

۶. وب: `npm install lottie-web` و در `main.tsx`:

```ts
registerTgsPlayer(() => import('lottie-web/build/player/lottie_light').then((m) => m.default))
```

`promo`، `guardian`، `member` و `uploader` سوار شده‌اند (uploader هنوز منتشر نشده).

### vpn (هنوز سوار نشده)

همان شش قدم، با این جاها (شمارهٔ مهاجرت را پیش از ساختن دوباره ببینید): مهاجرت
`internal/store/migrations/0018_emoji.sql`؛ به‌جای `run.CustomEmoji` در `cmd/vpnd/serve.go`؛
قابلیت در `internal/switches/switches.go`؛ پیام ادمین در `internal/bot/router.go` (`onMessage`)؛
دسترسی پنل `admin.Settings`؛ وب `web/src/main.tsx`.

پیش از سوار شدن، متن‌هایش ایموجی را معمولی نشان می‌دهند و دکمهٔ انتخابگر ندارند.

### ربات‌های خود پلتفرم (platformbots) — فقط طرح

ذخیره با همین بسته و یک جدول `emoji_items` به ازای هر ربات (instance = نام ربات)؛
`Telegram` با توکنی که platformbots برای آن ربات نگه می‌دارد؛ `Routes` پشت مجوز
اپراتور در پنل اصلی. پیاده نشده.

## سازندهٔ بنر

وب:

```tsx
<EmojiPicker call={call} place="channel" /* یا "bot" */ open={open}
  onPick={(e) => insert(`<tg-emoji emoji-id="${e.id}">${e.alt}</tg-emoji>`)} onClose={close} />
```

`EmojiArt` همان تصویر را در پیش‌نمایش می‌کشد. در Go: `emojilib.HTML(id, alt)` برای متن
HTML، `emojilib.Compose(pieces)` برای متن و entityها، و `emojilib.Fallback` (که
`run.EmojiLibrary` سوار می‌کند) اگر تلگرام نپذیرفت همان پیام را با ایموجی معمولی
دوباره می‌فرستد.

## دیده شدن در پنل

هر جا شناسهٔ ایموجی باشد (متن، دکمه، پیش‌نمایش، بنر، خود ویرایشگر) `webkit/src/emoji/art.ts`
آن را می‌کشد: `GET /api/emoji/kinds?ids=…` نوع و ایموجی معمولی را می‌گوید (دسته‌ای، هر
شناسه یک بار) و `GET /api/emoji/file/{id}` خود تصویر را (webp، webm یا tgs بازشده).
هیچ‌کدام پشت کلید `emoji_library` نیست. تا آماده شدن تصویر، و اگر نشد، ایموجی معمولی
دیده می‌شود. فقط آنچه روی صفحه است حرکت می‌کند، حداکثر ۳۲ تا، و با «کاهش حرکت» هیچ‌کدام.

برای دیدن با تصویرهای واقعی: `EMOJI_PICTURES=<پوشهٔ webm و webp> go run ./bottext/demo`.

متن‌ها و توضیح‌های دارای entity را `EmojiText` (`@kit/emoji`) می‌کشد؛ پیام همگانی HTML در
فهرست، پیش‌نویس و زیر کادر نوشتن کشیده می‌شود.

## برگشت نسخه

متنی که `<tg-emoji>` دارد در نسخهٔ قدیمی‌ترِ محصول به‌صورت تگ خام دیده می‌شود.
