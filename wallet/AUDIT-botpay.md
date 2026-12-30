# Audit — botpay

منبع: `github.com/mrjvadi/botpay` @ `18ceb4e` · ۹۰۴۸ خط Go · سه commit
دامنه: `botpay/` و `revenue-service/` در یک `go.work`

هر ادعا در این سند `file:line` دارد. هیچ چیزی از روی حدس نوشته نشده (`G-40`).

---

## ۱. معماری واقعی

```
Telegram ─┐
          ├─→ botpay (tgbot) ──┐
سرویس‌ها ─→ NATS pay.* ────────┴─→ wallet.Service → store (Postgres/GORM)
                                          ↑
TON chain → ton/watcher ─────────────────┘
```

- **هیچ REST API ای ندارد.** `cmd/main.go:127-129` صریح می‌گوید حذف شده؛
  تنها سرور HTTP، `metrics.ServeMetrics(":9091")` است
  (`cmd/main.go:181`). تنها `http.Client` خروجی در `internal/ton/watcher.go`
  برای واکشی تراکنش از API شبکهٔ TON است.
- **مسیر پول کاملاً روی NATS request/reply** است، با queue group
  `botpay-workers` (`internal/payresponder/responder.go:70-88`).
- subjectها: `pay.balance` · `pay.authorize` · `pay.deduct` · `pay.credit` ·
  `pay.transfer` · `pay.invoice.create` · `pay.invoice.status`، به‌علاوهٔ
  رویدادهای `wallet.updated` و `pay.completed.<service_id>`
  (`shared/protocol/subjects.go:300-330`).
- **دیتابیس از ۲۰۲۶-۰۷-۰۶ جداست** (`botpay` خودش)، قانونِ بدون کوئریِ متقاطع
  از قبل رعایت می‌شد (`NEEDS.md`).
- همهٔ کاربران **یک master address مشترک** دارند؛ تفکیکِ واریز با
  `comment` تراکنش انجام می‌شود (`pay_handle` یا کدِ فاکتور)
  (`internal/store/models.go:33-37`, `wallet_repo.go:16-19`).
  → یعنی هیچ آدرسِ on-chain per-user برای مهاجرت وجود ندارد.

---

## ۲. یافتهٔ اصلی: این دفتر double-entry نیست

`internal/store/models.go:218-220` می‌نویسد:

> «هر تراکنش دقیقاً دو entry دارد: یک debit + یک credit.
> مجموع همه entry ها همیشه باید صفر باشد (invariant).»

**این در کد برقرار نیست.**

| عملیات | تعداد entry | فایل |
|---|---|---|
| `Deposit` | یک `credit` | `wallet_repo.go:155` |
| `Deduct` | یک `debit` | `wallet_repo.go:243` |
| `AddCredit` | یک `credit` | `wallet_repo.go:300` |
| `Transfer` | دو entry، ولی دو ژورنالِ per-wallet جدا | `transfer.go:120-126` |

هیچ حسابِ طرفِ مقابلی وجود ندارد. واریز از «هیچ» می‌آید و برداشت به «هیچ»
می‌رود. جمعِ سراسریِ entryها هرگز صفر نیست و صفر بودنش هم جایی چک نمی‌شود.

آنچه واقعاً چک می‌شود یک اتحادِ **per-wallet** است
(`ledger.go:57-72`):

```
Σcredit − Σdebit  ==  wallet.ton_balance + wallet.credit
```

این یک ثابتِ ضعیف‌ترِ متفاوت است: «ژورنالِ این کیف‌پول با ستونِ موجودیِ
همین کیف‌پول می‌خواند». نه «پول از هیچ ساخته نشده».

**پس دفتر شاهد است، نه منبعِ حقیقت.** منبعِ حقیقت ستون‌های
`wallets.ton_balance` و `wallets.credit` اند که مستقیم `UPDATE` می‌شوند
(`wallet_repo.go:131`, `:217`, `:290`). دفتر موازی نوشته می‌شود و اگر
جا بیفتد، فقط `VerifyLedgerBalance` بعداً متوجه می‌شود.

> در طراحی جدید این وارونه است: دفتر منبعِ حقیقت است و موجودی projection.
> همین تفاوت، شکلِ کلِ مهاجرت را تعیین می‌کند (بخش ۵).

---

## ۳. باگ‌ها

### B1 — قفلِ ردیف در دو جای حساس **هیچ کاری نمی‌کند** 🔴

```go
db.Set("gorm:query_option", "FOR UPDATE")
```

- `internal/store/withdraw_repo.go:19`
- `internal/store/chain.go:44`

`gorm:query_option` یک API از **GORM نسخهٔ ۱** است. این ریپو روی
`gorm.io/gorm v1.25.10` یعنی **GORM v2** است (`go.mod:15`)، جایی که این
کلید دیگر خوانده نمی‌شود. قفل ساکت اعمال **نمی‌شود**.

بقیهٔ کد درست است و از `clause.Locking{Strength: "UPDATE"}` استفاده می‌کند
(`wallet_repo.go:120`, `:198`, `:279`, `transfer.go:52,57`) — یعنی این دو
مورد از کدِ قدیمی‌تر کپی شده‌اند و جا مانده‌اند.

پیامد:

1. **TOCTOU برداشت هنوز باز است.** `NEEDS.md` بندِ ۱ را «رفع‌شده» علامت زده
   و کامنتِ `withdraw_repo.go:13-15` هم ادعای «داخل همان تراکنش با
   SELECT FOR UPDATE» می‌کند — ولی قفل وجود ندارد. دو درخواستِ برداشتِ
   هم‌زمان می‌توانند هر دو از `HasEnough` رد شوند و `frozen` را بالاتر از
   موجودیِ واقعی ببرند.
2. **زنجیرهٔ هش بدون محافظ است.** `lastChainEntryTx` قرار بود جلوی گرفتنِ
   `Seq` تکراری توسط دو تراکنش هم‌زمان را بگیرد. نمی‌گیرد. تنها چیزی که
   نجات می‌دهد `uniqueIndex` روی `Seq` است
   (`models.go:225`) — یعنی به‌جای خرابی، تراکنش با خطا می‌افتد.
   بلند شکست می‌خورد، که بهتر از خراب‌شدن است، ولی طراحی‌شده نبوده.

**رفع:** هر دو به `clause.Locking{Strength: "UPDATE"}` تغییر کنند.

### B2 — `Deduct` اول چک می‌کند، بعد قفل می‌گیرد 🔴

`wallet_repo.go:186-206`:

```go
if ref != "" {
    ...First(&existing)          // ← جست‌وجوی تکراری، بدون هیچ قفلی
}
var w Wallet
db.Clauses(clause.Locking{Strength: "UPDATE"}).First(&w)   // ← قفل، بعد از چک
```

دو درخواستِ کاملاً یکسانِ هم‌زمان (retry سمت کلاینت روی timeout — دقیقاً
سناریویی که کامنتِ `:181-184` می‌خواهد پوشش بدهد) می‌توانند **هر دو** از
چکِ وجود رد شوند، بعد روی قفل سریالایز شوند، و **هر دو کسر کنند**.

`AddCredit` ترتیب را درست انجام می‌دهد: اول قفل، بعد چک
(`wallet_repo.go:279-295`) و کامنتش هم همین را توضیح می‌دهد.
`Deduct` همان الگو را ندارد.

بدتر: هیچ unique constraint روی `(wallet_id, service_id, ref, type)` وجود
ندارد تا لایهٔ دومِ دفاع باشد — `models.go` هیچ index مرکبی تعریف نکرده.
کامنتِ `AddCredit` در `:281` از «constraint DB» حرف می‌زند که وجود ندارد.

**رفع:** قفلِ کیف‌پول قبل از چکِ تکراری، **و** یک partial unique index روی
`(wallet_id, service_id, ref, type)` where `ref <> ''`.

### B3 — پول به‌صورت `float64` از مرزِ سرویس عبور می‌کند 🟠

هر request/response در `shared/protocol/subjects.go` مبلغ را
`AmountTON float64` می‌فرستد (`:262`, `:351`, `:369`, `:311`).
تبدیل (`internal/wallet/wallet.go:376`):

```go
func TONToNano(ton float64) int64 { return int64(ton * 1e9) }
```

دو مشکل: **truncate است نه round**، و float64 نمی‌تواند همهٔ مقادیرِ نانو را
دقیق نگه دارد. `validAmount` فقط NaN/Inf/سقف را می‌گیرد
(`payresponder/responder.go:124-129`)، نه دقتِ گردکردن را.

`NEEDS.md` بندِ ۲ همین را ثبت کرده و **هنوز باز است**.

واحدِ درست `nano` است و در DB هم همان است. float فقط در لایهٔ wire نشسته.

### B4 — `Seq` هم autoIncrement است هم دستی پر می‌شود 🟠

`models.go:225`: `Seq int64 \`gorm:"uniqueIndex;autoIncrement"\``
ولی `chain.go:69-73` خودش `e.Seq = prevSeq + 1` را قبل از insert ست می‌کند،
و هش روی همین `Seq` محاسبه می‌شود (`chain.go:29-31`).

مخلوطِ مقداردهیِ اپلیکیشن با autoincrementِ دیتابیس روی ستونی که در hash
هست، شکننده است. با B1 ترکیب می‌شود.

### B5 — واحدِ `Credit` در مستندات متناقض است 🟡

`models.go:30-32`:

```go
// Credit موجودی اعتبار داخلی
// واحد: صدم TON (برای دقت بیشتر)
Credit int64 `gorm:"default:0"` // در واحد nano-TON
```

دو خطِ پشتِ سرِ هم، دو واحدِ متفاوت. کد همه‌جا nano رفتار می‌کند
(`wallet_repo.go:290`, `models.go:57`). روی یک فیلدِ پولی، اختلافِ مستندات
همان جایی است که حادثه شروع می‌شود.

---

## ۴. چیزهایی که خوب‌اند و باید بمانند

**`ComputeServiceKey` / `ValidateServiceKey`** (`shared/pkg/auth/auth.go:93-130`)
— HMAC-SHA256 با مقایسهٔ constant-time. کامنتِ `:78-91` صادقانه سوراخِ
قبلی را مستند می‌کند: چون همهٔ سرویس‌ها یک user/pass مشترکِ NATS دارند،
هر کسی می‌توانست خودش را «botmanager» معرفی کند و موجودی بسازد یا خالی کند.

**fail-closed بودنِ authorize** (`payresponder/responder.go:30-33`, `:105-109`)
— اگر `SERVICE_HMAC_SECRET` تنظیم نشده باشد، **همه چیز رد می‌شود**، نه اینکه
باز شود. دقیقاً `G-32`. این را عیناً به wallet منتقل می‌کنم.

**زنجیرهٔ هش** (`internal/store/chain.go`) — SHA256 روی
`Seq|TxID|WalletID|Type|Amount|BalanceAfter|PrevHash`، و `VerifyChain`
کلِ زنجیره را با سه چک (پیوستگیِ Seq، تطابقِ PrevHash، بازمحاسبهٔ Hash)
می‌پیماید. tamper-evidenceِ واقعی در برابرِ `UPDATE` مستقیم در دیتابیس.
**این لایه ارزش دارد و روی دفترِ double-entry جدید هم می‌نشیند.**

**`chainguard`** (`internal/chainguard/guard.go`) — پایشِ دوره‌ای و هشدار.

**idempotency واریز روی `tx_hash`** (`wallet_repo.go:113-117`).

**تفکیکِ عمدیِ credit از TON در `Transfer`** (`transfer.go:82-95`) — اعتبارِ
غیرقابل‌برداشت نباید به TONِ قابل‌برداشت تبدیل شود. **این یک قانونِ دامنه
است، نه جزئیاتِ پیاده‌سازی** و باید در طراحی جدید صریح شود.

**`validAmount`** (`responder.go:124-137`) — NaN/Inf/منفی/سقف.

---

## ۵. نکتهٔ مهم: `NEEDS.md` در دو جا کهنه است

| ادعا | واقعیت |
|---|---|
| بندِ ۱: TOCTOU برداشت «رفع شد» | ❌ به‌خاطر B1 هنوز باز است |
| `revenue-service` به `http://botpay:8087/api/v1/pay/*` می‌زند و شکست می‌خورد | ✅ **رفع شده** — حالا `natspayAdapter` روی `natspayclient` است (`revenue-service/cmd/main.go:139-157`) |

بندِ ۲ (truncate) و بندِ ۳ (NATS بدون ACL) هنوز بازند.

---

## ۶. نگاشتِ داده به مدلِ جدید

مدلِ فعلی دو ستونِ موجودی دارد؛ مدلِ جدید دو **دارایی** دارد. نگاشت مستقیم است:

| botpay | wallet جدید |
|---|---|
| `wallets.ton_balance` | موجودیِ حسابِ `user:<tg>` در دارایی `TON` |
| `wallets.credit` | موجودیِ حسابِ `user:<tg>` در دارایی `CREDIT` |
| `wallets.frozen` | یک hold فعال روی حسابِ `hold:<tg>` |
| `transactions` type=`deposit` | انتقال از `chain:TON` → `user:<tg>` |
| `transactions` type=`withdraw` | انتقال از `user:<tg>` → `chain:TON` |
| `transactions` type=`payment` | انتقال از `user:<tg>` → `system:revenue` |
| `transactions` type=`credit_add` | انتقال از `system:issuance:CREDIT` → `user:<tg>` |
| `ledger_entries` | تاریخچه — عیناً نگه داشته می‌شود، مهاجرت نمی‌شود |

سه چیز که نگاشت را غیرتریویال می‌کند:

**الف) `CREDIT` الان ۹ رقم اعشار دارد، نه ۲.** در botpay اعتبار هم در واحدِ
nano ذخیره می‌شود. در `money.NewRegistry()` من `CREDIT` را با `Decimals: 2`
تعریف کردم. **باید به ۹ تغییر کند** وگرنه هر مقدار ۱۰⁷ برابر غلط می‌شود.
این تصمیمِ توست: یا اعشار را ۹ کنیم تا مهاجرت ۱:۱ باشد، یا در مهاجرت تقسیم
کنیم و دقت از دست برود. **پیشنهاد: ۹.**

**ب) قانونِ «اول اعتبار، بعد TON».** `HasEnough` این دو را برای خرج‌کردن
یکی می‌بیند (`models.go:64-66`) و `Deduct` اول از `credit` کم می‌کند بعد از
TON (`wallet_repo.go:208-215`). در مدلِ جدید این‌ها دو دارایی مستقل‌اند و
`Amount.Add` عمداً جمعشان را رد می‌کند. پس این قانون باید به **یک سیاستِ
پرداختِ صریح** در لایهٔ بالاتر تبدیل شود: یک `Pay` که دو تراکنشِ جدا پست
می‌کند (اول CREDIT تا سقفِ موجودی، بقیه TON)، نه یک جمعِ ضمنی.
این در واقع بهتر است: امروز موجودیِ کل یک عددِ جمع‌شده است که در گزارش‌ها
نمی‌شود تفکیکش کرد.

**ج) `CREDIT` قابلِ برداشت نیست.** امروز با تفکیکِ credit/TON در `Transfer`
حفظ می‌شود. در مدلِ جدید باید یک قانونِ صریح باشد: هیچ تراکنشی نمی‌تواند
`CREDIT` را به حسابِ `chain:*` ببرد. این را می‌شود در ledger enforce کرد.

---

## ۷. ترتیبِ پیشنهادیِ کار

```
۰. رفعِ B1 و B2 در botpay فعلی            ← مستقل از بازنویسی، همین حالا
۱. auth روی NATS (G-31 / NEEDS بندِ ۳)     ← بزرگ‌ترین ریسکِ ریشه‌ای
۲. تصمیم: Decimals برای CREDIT             ← بلاکرِ مهاجرت
۳. wallet: سیاستِ پرداخت + قانونِ عدمِ برداشتِ CREDIT
۴. wallet: Postgres + migration + لایهٔ NATS
۵. سازگاریِ رو به عقبِ subjectهای pay.*     ← مصرف‌کننده‌ها نباید بشکنند
۶. مهاجرتِ داده + اجرای موازی + مقایسه
```

**چرا گام ۰ اول است:** B1 و B2 روی سرویسی که **همین الان زنده است** اثر
دارند. بازنویسی هفته‌ها طول می‌کشد؛ این دو رفع، هر کدام چند خط‌اند.
اگر موجودیِ واقعیِ TON روی این سیستم نشسته، گام ۰ و ۱ قبل از هر کارِ
دیگری‌اند.

**گام ۵ حیاتی است:** مصرف‌کننده‌های شناخته‌شده روی `pay.*`:
`botmanager` · `uploader-bot` · `ads-bot` · `revenue-service` ·
`community-service` و هر `bot_<BotID>`. سرویسِ جدید باید **همان subjectها با
همان شکلِ پیام** را جواب بدهد تا مهاجرت بدونِ قطعی باشد — حتی با وجودِ B3.
تغییرِ wire به int64 nano یک `v2` جداگانه است، نه بخشی از بازنویسی.

---

## ۸. سؤالی که هنوز جواب ندارد

**آیا موجودیِ واقعیِ TON روی این سیستم هست یا هنوز تست است؟**

اگر هست: ترتیبِ بالا اجباری است و مهاجرتِ داده نیاز به dry-run،
اجرای موازیِ دو سیستم و مقایسهٔ موجودی‌ها دارد.
اگر نیست: می‌شود گام ۶ را ساده گرفت و مستقیم روی مدلِ جدید رفت.
