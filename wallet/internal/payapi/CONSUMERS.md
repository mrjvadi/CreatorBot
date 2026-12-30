# مصرف‌کننده‌های `pay.*` — آنچه واقعاً فرستاده می‌شود

از روی سورسِ ۱۰ ریپو، نه از روی مستندات. هر ادعا `file:line` دارد.

ریپوهای بررسی‌شده: `botpay`، `adsbot`، `agentmanager`، `checkMemberBot`،
`imageCreatobot`، `imageRegistry`، `licenseSystem`، `communitySystem`،
`revenueSystem`، `rulesCreatorBot`.

---

## ۱. دو ریپو خالی‌اند

`revenueSystem` و `rulesCreatorBot` **هیچ فایل Go ندارند** — فقط `.git` و
چند فایلِ community. کدِ revenue-service که واقعاً وجود دارد داخلِ ریپوی
`botpay` است (`botpay/revenue-service/`)، نه در `revenueSystem`.

یعنی نقشهٔ «هر سرویس یک ریپو» با واقعیت نمی‌خواند و قبل از هر پلنِ
یکپارچه‌سازی باید روشن شود کدام ریپو منبعِ حقیقتِ کدام سرویس است.

## ۲. قرارداد در شش ریپو کپی شده

`shared/protocol/subjects.go` — ۵۶۵ خط — در این ریپوها **بایت‌به‌بایت یکسان**
است:

```
botpay · adsbot · agentmanager · checkMemberBot · imageCreatobot · licenseSystem
```

`shared/natspayclient/client.go` هم کپی شده و تنها تفاوتش مسیرِ importها است
(`github.com/mrjvadi/botpay/...` در برابر `github.com/mrjvadi/adsbot/...`).

هنوز واگرا نشده‌اند. ولی شش کپی که باید دستی هم‌گام بمانند، `M-01` را دقیقاً
توصیف می‌کند: «یک type یا در contracts است یا در خودِ سرویس؛ کپیِ موازی ممنوع،
چون بلافاصله از هم واگرا می‌شوند». این تنها دلیلی است که `platform-contracts`
لازم دارد — و تا وقتی این شش کپی سرِ جایشان‌اند، اولین تغییرِ فراموش‌شده یک
قطعیِ ساکت است.

---

## ۳. چه کسی چه چیزی می‌فرستد

### `pay.credit`

| فراخوان | ref | فایل |
|---|---|---|
| ads-bot، پاداش عضویت | `join_reward:<rental_id>:<reward_id>` | `adsbot/internal/tgbot/lockrental.go:381` |
| ads-bot، سهمِ مالک | همان الگو | `adsbot/internal/tgbot/lockrental.go:418` |
| revenue-service | ref از خودِ earning | `botpay/revenue-service/cmd/main.go:144` |
| ادمینِ botpay | `manual:<uuid>` | `botpay/internal/tgbot/handlers_admin.go:256` |

**`Credit` هیچ‌وقت `IdempotencyKey` نمی‌فرستد** — فقط `Reason` و `Ref` را
با یک مقدار پر می‌کند (`natspayclient/client.go:273-281`). responder هم
`ref` خالی را صریحاً رد می‌کند (`payresponder/responder.go:332`). پس
idempotency اینجا کاملاً به `ref` وابسته است.

### `pay.deduct`

| فراخوان | reason / key | فایل |
|---|---|---|
| `DeductForService` | هر سه برابرِ `plan:<planID>:attempt:<attemptID>` | `natspayclient/client.go:258-270` |
| revenue-service | reason=desc، key=ref | `botpay/revenue-service/cmd/main.go:151` |

`Deduct` ساده `ref` را خالی می‌گذارد و فقط `IdempotencyKey` را پر می‌کند
(`client.go:196-198`)؛ responder با `ref = req.Ref` و در نبودش
`ref = req.IdempotencyKey` آن را جبران می‌کند (`responder.go:273-278`).

**نکته:** `DeductForService` بدونِ `attemptID` خطا می‌دهد
(`client.go:259-261`) — یعنی لااقل این مسیر کلیدِ پایدار دارد.

### `pay.balance`، `pay.authorize`، `pay.transfer`، `pay.invoice.*`

بدونِ حالتِ خاص. `Authorize` قبل از اولین دسترسی صدا زده می‌شود
(`client.go:119`).

---

## ۴. سه چیزی که ولتِ جدید **باید** حفظ کند

### ۴.۱ رویدادِ `wallet.updated` — غیرقابل‌مذاکره

هر کلاینت موجودی را در Redis با کلیدِ `wallet:<telegram_id>` کش می‌کند
(`client.go:73`) و **اول از کش می‌خواند، بعد از NATS**
(`client.go:76-95`). تنها چیزی که کش را باطل می‌کند اشتراک در
`wallet.updated` است (`client.go:245-257`).

اگر ولتِ جدید این رویداد را منتشر نکند، **هر سرویس تا انقضای TTL موجودیِ
کهنه نشان می‌دهد** — از جمله بعد از یک پرداختِ موفق.

### ۴.۲ کشِ مشترکِ Redis

botpay خودش هم در همان کلید می‌نویسد
(`payresponder/responder.go:42-57`, `:294`, `:347`) و کامنتش می‌گوید
«botpay = تنها نویسنده» — که درست نیست، چون کلاینت‌ها هم در همان کلید
می‌نویسند (`client.go:107-112`).

این stateِ businessِ مشترک بین سرویس‌هاست و `G-20`/`G-23` را نقض می‌کند.
برای سازگاری باید فعلاً بماند، ولی باید به‌عنوان بدهی ثبت شود: کلید و
شکلِ JSON اش بخشی از قرارداد است بدونِ اینکه جایی به‌عنوان قرارداد نوشته
شده باشد.

### ۴.۳ کدهای خطای عددی

کلاینت کمبودِ موجودی را با `resp.Code == ErrCodeInsufficientBalance` تشخیص
می‌دهد (`client.go:216-218`)، نه با متنِ خطا. پس کدها ثابت‌اند:

```
0 = none · 1 = unauthorized · 2 = insufficient_balance · 3 = internal
```

---

## ۵. یک فسیلِ خطرناک در کامنت

`RefundService` این‌طور مستند شده (`client.go:294`):

> «استرداد در صورت شکست provisioning (**کسر منفی = افزودن**)»

پیاده‌سازی‌اش `Credit` صدا می‌زند، پس امروز بی‌خطر است. ولی کامنت یادگارِ
طراحی‌ای است که استرداد را با کسرِ مقدارِ منفی انجام می‌دهد — همان چیزی که
گفتی باید از همه‌جا حذف شود.

در ولتِ جدید این غیرقابلِ نوشتن است: `money.Positive` عددِ منفی را نه
می‌سازد و نه decode می‌کند. ولی کامنت باید پاک شود، وگرنه اولین کسی که
`RefundService` را بازنویسی می‌کند از روی آن کار می‌کند.

---

## ۶. جمع‌بندی برای `payapi`

responderِ ولت باید این‌ها را جواب بدهد:

```
pay.balance · pay.authorize · pay.deduct · pay.credit · pay.transfer
pay.invoice.create · pay.invoice.status
```

با queue group `botpay-workers`، و منتشر کند:

```
wallet.updated · pay.completed.<service_id>
```

و سه قاعده‌ای که از این بررسی بیرون آمد:

۱. `credit` بدونِ `ref` رد می‌شود — مثل امروز.
۲. `deduct` بدونِ `ref` **و** بدونِ `idempotency_key` باید رد شود. botpay
   به `reason` برمی‌گشت، که وعدهٔ دروغینِ idempotency می‌داد: دو سرویس با
   `reason` یکسان برای کارِ متفاوت برخورد می‌کردند.
۳. کلید با `service_id` و `telegram_id` scope می‌شود تا برخوردِ بین‌سرویسی
   ممکن نباشد.
