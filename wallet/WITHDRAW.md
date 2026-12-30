# انتقال بین کاربران و برداشت (P2P و Withdraw)

وضعیت: کد و تست‌شده روی Postgres واقعی، ۲۰۲۶-۱۱-۰۶. هنوز هیچ رباتِ تلگرامی ساخته نشده؛
این سند backend است. مصرف‌کنندهٔ اصلی `walletbot` است (رجوع `STRUCTURE.md`).

## تصمیم‌های مالک (ثابت)

- برداشت = **درخواست + تأییدِ اپراتور**. مبلغ در لحظهٔ درخواست hold می‌شود؛ اپراتور در پنل
  تأیید می‌کند و TON را **دستی از کیفِ خودش** می‌فرستد. روی هیچ سروری کلیدِ خصوصی نیست و
  هیچ‌جای این کد روی زنجیره چیزی نمی‌فرستد.
- انتقالِ کاربر به کاربر وجود دارد، با **سقفِ روزانه که داخلِ walletd اعمال می‌شود**، تا خسارتِ
  یک رباتِ نفوذشده محدود بماند.
- عملیاتِ ادمین فقط پشتِ نقشِ `panel`. نقش‌های ربات هیچ subjectِ ادمین ندارند.

## ۱. subjectها

همه در `platform-contracts/wallet/v1/wallet.go`، هرکدام با متادیتای PC-05.

| subject | نوع | فراخوان مجاز | کار |
|---|---|---|---|
| `svc.v1.wallet.statement` | query | `walletbot`، `panel` | ریز حسابِ خودِ کاربر، تازه‌ترین اول، با cursor |
| `svc.v1.wallet.limits` | query | `walletbot`، `panel` | محدودیت‌هایی که walletd اعمال می‌کند: حداقل و کارمزد برداشت، سقفِ pending، سقفِ هر انتقال و سقفِ روزانه؛ با `telegram_id` باقی‌ماندهٔ امروزِ همان کاربر (فقط می‌خواند، چیزی مصرف نمی‌کند). فرانت‌اند به‌جای کپیِ env از همین نشان می‌دهد |
| `svc.v1.wallet.notices.claim` | command | **فقط** `walletbot` | تا `limit` (حداکثر ۵۰) یادآورِ تحویل‌نشده را برای ۲ دقیقه lease می‌کند (`for update skip locked`؛ دو replica هرگز یک ردیف نمی‌گیرند) |
| `svc.v1.wallet.notices.ack` | command | **فقط** `walletbot` | `delivered`/`dead` ردیف را می‌بندند، `retry` lease را آزاد می‌کند؛ idempotent (نتیجهٔ اول می‌ماند) |
| `svc.v1.wallet.p2p` | command | **فقط** `walletbot` | TON از کاربری به کاربرِ دیگر |
| `svc.v1.wallet.withdraw.request` | command | **فقط** `walletbot` | درخواستِ برداشت (hold) |
| `svc.v1.wallet.withdrawals` | query | `walletbot`، `panel` | فهرستِ درخواست‌های یک کاربر |
| `svc.v1.wallet.withdraw.cancel` | command | **فقط** `walletbot` | لغو توسطِ خودِ کاربر، فقط تا وقتی pending است |
| `svc.v1.wallet.admin.withdrawals` | query | `panel` | صفِ همهٔ کاربران، با فیلترِ status |
| `svc.v1.wallet.admin.withdraw.claim` | command | `panel` | «شروع پرداخت»: `pending → processing`، **پیش از** فرستادنِ TON |
| `svc.v1.wallet.admin.withdraw.decide` | command | `panel` | تأیید (با `tx_hash`، فقط از `processing`) یا ردّ (با دلیل، از `pending` یا `processing`) |
| `svc.v1.wallet.admin.withdraw.totals` | query | `panel`، `creator` | جمعِ pending/sent برای reconcilerِ creator؛ بدونِ آدرس و کاربر |

فهرستِ سرویس‌های مجاز در خودِ walletd چک می‌شود (بعد از HMAC) و با env قابل‌تنظیم است
(`ADMIN_SERVICES`، `TOTALS_SERVICES`)؛ NATS (`platform-nats/roles.go`) لایهٔ دوم است.

کدهای خطا (در `errorsv1.Details["reason"]`):

| reason | code | معنی |
|---|---|---|
| `recipient_unknown` | failed_precondition | گیرنده کیف ندارد (هیچ‌وقت برایش ساخته نمی‌شود) |
| `self_transfer` | invalid_argument | فرستنده = گیرنده |
| `daily_cap_exceeded` | failed_precondition | از سقفِ روزانهٔ فرستنده (روزِ UTC) می‌گذرد |
| `p2p_over_limit` | invalid_argument | از سقفِ هر انتقال می‌گذرد |
| `unsupported_asset` | invalid_argument | P2P فقط TON |
| `withdraw_below_min` | invalid_argument | کمتر از حداقلِ برداشت |
| `not_withdrawable` | failed_precondition | CREDIT (یا هر assetِ غیر TON) |
| `bad_address` | invalid_argument | آدرس TON معتبر نیست (طول، alphabet، CRC، tag، testnet، workchain) |
| `bad_memo` | invalid_argument | memo بیش از ۱۲۰ بایت، UTF-8 نامعتبر یا کاراکتر کنترلی |
| `bad_tx_hash` | invalid_argument | hashِ تأیید خالی/غیرمجاز |
| `duplicate_tx_hash` | failed_precondition | این hash برداشتِ دیگری را تسویه کرده |
| `withdraw_pending_limit` | failed_precondition | کاربر به سقفِ درخواست‌های pending رسیده |
| `not_cancellable` | failed_precondition | درخواست دیگر pending نیست (از جمله وقتی اپراتور claim کرده است) |
| `not_claimed` | failed_precondition | تأیید برای درخواستی که claim نشده |
| `already_decided` | failed_precondition | تصمیمِ قبلی گرفته شده (تأیید/ردّ/لغو)، یا اپراتورِ دیگری claim کرده (پیام نامِ او را می‌گوید) |
| `withdrawal_not_found` | not_found | نیست، یا مالِ کاربرِ دیگری است (فرقی گذاشته نمی‌شود) |
| `service_not_allowed` | permission_denied | این سرویس مجاز به این subject نیست |
| `insufficient_funds`، `key_reused` | — | همان‌ها که از قبل بودند |

## ۲. P2P

- فقط serviceِ `walletbot`. **`walletbot` در `DEBIT_POLICY` نیست** و نباید بیاید؛ علاوه بر آن
  خودِ walletd رباتی‌ها (`walletbot`، `creatorbot`، `adsbot`) را روی `transfer`، `pay`، `hold`،
  `capture`، `release` صریحاً رد می‌کند (`permission_denied` / `service_not_allowed`)، حتی اگر
  کسی اشتباهاً آن‌ها را در `DEBIT_POLICY` بنویسد.
- فقط TON، مبلغ > ۰، فرستنده ≠ گیرنده، حداکثر `P2P_MAX_PER_TRANSFER_MINOR` در هر انتقال.
- گیرنده باید **از قبل کیف داشته باشد** (`user:<id>:TON` موجود)؛ غلط‌تایپِ شناسه نباید پول را
  گیر بیندازد. فرستنده هم اگر کیف ندارد `insufficient_funds` (چیزی ساخته نمی‌شود).
- سقفِ روزانه در جدولِ `p2p_daily_usage` (migration `0004`)، **در همان تراکنشِ پستِ دفتر**:
  ابتدا posting (که ردیفِ موجودیِ فرستنده را قفل می‌کند) و بعد یک upsert شرطی
  `used + amount <= cap`. دو انتقالِ هم‌زمان نمی‌توانند هم‌زمان از سقف رد شوند؛ ردِّ سقف کلِ
  تراکنش (posting هم) را rollback می‌کند؛ **replayِ idempotent هرگز به upsert نمی‌رسد** و
  چیزی مصرف نمی‌کند (حتی اگر روزِ UTC عوض شده باشد). روز = تاریخِ UTCِ ساعتِ تزریق‌شده.
- idempotency: `walletbot:<IdempotencyKey>`؛ همان کلید با مبلغِ دیگر = `key_reused`.

### posting

| رویداد | ثبت |
|---|---|
| P2P (`reason=p2p`) | `user:A:TON −x` ، `user:B:TON +x` |

## ۳. برداشت

### ماشینِ حالت

```
              ┌── cancel (کاربر، فقط pending) ──────────▶ cancelled
 request ─▶ pending ── reject (اپراتور + دلیل) ───────────▶ rejected
              └── claim (اپراتور، «شروع پرداخت») ─▶ processing
                                   ├── reject (اپراتور: «چیزی فرستاده نشد») ─▶ rejected
                                   └── approve (اپراتور + tx_hash) ─────────▶ sent
```

**چرا `processing`.** بدونِ آن، اپراتور TON را می‌فرستاد و تا ثبتِ hash، درخواست `pending` می‌ماند؛
کاربر TON را می‌دید، «لغو» می‌زد، hold آزاد می‌شد و هر دو را داشت (پرداختِ دوباره). حالا
اپراتور **پیش از ارسال** claim می‌کند (پنل: «شروع پرداخت» که آدرس، مبلغ و memo را نشان می‌دهد) و از
آن لحظه کاربر نمی‌تواند لغو کند (`not_cancellable`). فقط claim اجازهٔ approve می‌دهد؛ approveِ
`pending` با `not_claimed` رد می‌شود. claim هیچ posting ندارد (پول همچنان hold است).

حرکت‌های مجاز را trigger هم اعمال می‌کند: `pending→sent` و `processing→cancelled` و
`processing→pending` و تغییرِ `claimed_by` در خودِ دیتابیس رد می‌شوند (۶ مورد در `invariants_test.sql`).
ردیفِ `processing`: `claimed_by`/`claimed_at` دارد، بدونِ decider، hash یا sent_tx.

`sent`، `rejected`، `cancelled` پایانی‌اند. تغییرِ آن‌ها (و حذفِ هر ردیف، و ویرایشِ مبلغ/آدرس/fee
ردیفِ pending) را trigger در دیتابیس رد می‌کند (migration `0005`).

### posting هر گذار

hold مبلغ را در `hold:<id>:TON` نگه می‌دارد؛ شناسهٔ hold برابر `walletd:withdraw:<withdrawal id>`.

| گذار | reason | ثبت |
|---|---|---|
| request | `withdraw.hold` | `user:N:TON −amount` ، `hold:N:TON +amount` |
| claim | — | هیچ (فقط ردیف `processing` می‌شود؛ hold می‌ماند) |
| cancel (فقط pending) | `withdraw.release` | `hold:N:TON −amount` ، `user:N:TON +amount` |
| reject (pending یا processing) | `withdraw.release` | `hold:N:TON −amount` ، `user:N:TON +amount` |
| **approve** | `withdraw.sent` | `hold:N:TON −amount` ، **`chain:ton +(amount−fee)`** ، `system:revenue +fee` |

`payout = amount − fee` همان چیزی است که اپراتور روی زنجیره می‌فرستد و کاربر دریافت می‌کند.
`fee` در لحظهٔ درخواست در ردیف ثبت می‌شود، پس تغییرِ env روی درخواست‌های pending اثری ندارد.
همهٔ postingها هر asset را به صفر جمع می‌زنند؛ پولی ساخته یا گم نمی‌شود.

### چرا `chain:ton` و چطور فقط مسیرِ برداشت به آن می‌نویسد

`chain:ton` (party: `external:ton`) تا اینجا فقط **منبع** بود: واریزِ خودکار از آن اعتبار می‌گرفت
و `−balance(chain:ton)` یعنی «مجموعِ TON واردشده». برداشت یعنی TON از پلتفرم خارج می‌شود؛ در دفتر
این یعنی `chain:ton` کمتر منفی شود (هر حرکتی که ارزش را از دفتر بیرون ببرد همین است). پس:

- `−balance(chain:ton)` حالا **خالص** است: واریزها منهای payoutهای تأییدشده. reconciler خودکار
  درست می‌شود (بخشِ ۵).
- برای هر فراخوانِ دیگر `chain:ton` هنوز **مقصد ممنوع** است: `transfer`/`pay`/`hold`/`capture` با
  `external_party_not_allowed` رد می‌شوند (تست `TestChainTonIsRefusedAsADestinationToEveryCaller`
  برای ۵ سرویس).
- قفلِ دوم در **خودِ دیتابیس** (trigger در `0005`، `entries_external_inflow_is_a_withdrawal`): هر
  entryِ مثبت روی حسابِ `external` فقط وقتی پذیرفته می‌شود که تراکنشش `sent_tx`ِ یک برداشتِ
  `status='sent'` باشد و مبلغش دقیقاً `amount−fee` همان برداشت. پس نه یک script، نه سرویسِ آینده،
  نه باگِ همین کد نمی‌تواند پول را بدونِ برداشتِ تأییدشده به بیرون ببرد.
  `migrations/invariants_test.sql` این‌ها را اثبات می‌کند (۱۳ حالتِ جدیدِ must_fail + posting درستِ موفق).
- ترتیب در approve: ردیف `sent` می‌شود و `sent_tx` می‌گیرد، **سپس** posting همان تراکنش؛ هردو در یک
  تراکنشِ دیتابیس. trigger آن‌وقت ردیف را می‌بیند.

### approve / cancel / reject — چرا هرگز دوبار پول جابه‌جا نمی‌شود

هر گذار با یک claim شروع می‌شود: `update withdrawals set status=… where id=$1 and status='pending'
returning …`. این قفلِ ردیف را می‌گیرد و فقط برای یک فراخوان موفق است. بازنده صفر ردیف می‌بیند و
علتش را می‌خواند. ترتیبِ قفل در همهٔ گذارها یکی است: ردیفِ برداشت ← ردیفِ hold ← حساب‌ها (مرتب).

| وضعیتِ فعلی | approve | reject | cancel (کاربر) | claim |
|---|---|---|---|---|
| pending | `not_claimed` | rejected | cancelled | processing |
| processing | sent | rejected | `not_cancellable` | همان اپراتور و کلید: replay؛ وگرنه `already_decided` (با نامِ claimer) |
| sent | همان `decide_key` و همان hash: replay؛ وگرنه `already_decided` | `already_decided` | `not_cancellable` |
| rejected | `already_decided` (همان کلید و دلیل: replay) | همان | `not_cancellable` |
| cancelled | `already_decided` | `already_decided` | replay (idempotent) |

- claim و cancel هم‌زمان: دقیقاً یک نتیجه (تست ۴۰ دور: claim ۳۷ بار، cancel ۳ بار برد؛ موجودی و
  chain:ton با تعدادِ claimهای تسویه‌شده می‌خواند). اگر claim ببرد، cancel `not_cancellable` می‌گیرد.
- approve و cancel هم‌زمان (approve = claim + ثبتِ hash): دقیقاً یک نتیجه. تست ۴۰ دور با goroutine و پایان‌بندیِ ترازِ دفتر
  (`TestApproveRacingCancelHasExactlyOneOutcome`: در اجرای ثبت‌شده approve ۱۳ بار، cancel ۲۷ بار
  برد؛ chain:ton و موجودی کاربر دقیقاً با تعدادِ approveها می‌خواند). ۱۲ تصمیمِ هم‌زمان (۴ approve،
  ۴ reject، ۴ cancel) = یک اثر.
- `tx_hash` یکتا (`withdrawals_tx_hash_key`، partial unique): یک hash دو برداشت را تسویه نمی‌کند.
  approveِ ردشده برای hashِ تکراری ردیف را pending می‌گذارد و hold دست‌نخورده می‌ماند.
- ردّ، `reject_reason` را نگه می‌دارد و کاربر در `withdrawals` می‌بیند.
- سقفِ pending (`WITHDRAW_MAX_PENDING`، پیش‌فرض ۱؛ **pending + processing** را می‌شمارد): هنگام درخواست، پس از قفلِ حساب‌های کاربر شمرده
  می‌شود، پس ۱۰ درخواستِ هم‌زمان فقط یکی موفق می‌شود.
- موجودی کافی نبودن: hold در همان تراکنشِ درج ردیف شکست می‌خورد ← **ردیفی باقی نمی‌ماند**.
- idempotency درخواست: `request_key` (یکتا) روی ردیف؛ تکرارِ همان کلید همان ردیف را برمی‌گرداند و
  hold دوباره نمی‌گیرد؛ همان کلید با مبلغ/آدرسِ دیگر `key_reused`.

### آدرس

`internal/tonaddr`، بدونِ شبکه: ۴۸ نویسهٔ base64 یا base64url (نه مخلوط)، ۳۶ بایت، CRC16-XMODEM روی
۳۴ بایتِ اول، tag ∈ {`0x11` bounceable، `0x51` non-bounceable}، **پرچمِ testnet (`0x80`) ردّ**،
workchain فقط `0` (basechain). شکلِ raw (`0:abc…`) ردّ است چون checksum ندارد. تست: دو آدرسِ منتشرشده
در مستنداتِ TON (CRC مستقل از encoder خودمان اعتبارسنجی می‌شود)، تغییرِ تک‌تکِ هر ۴۸ نویسه، و
ردّ‌های ساختاری. ذخیره می‌شود همان رشتهٔ trim‌شده که کاربر داد. برای عادتِ اپراتور: masterchain
(`-1`) عمداً پذیرفته نمی‌شود.

memo اختیاری، حداکثر ۱۲۰ **بایت**، UTF-8 معتبر، بدونِ کاراکترِ کنترلی (newline هم).

### کارِ اپراتور

۱) در پنل صف را می‌بیند (`admin.withdrawals`، `status=pending`). ۲) **«شروع پرداخت»** = `admin.withdraw.claim`
(از این لحظه کاربر نمی‌تواند لغو کند). ۳) آدرس، مبلغِ `payout` و memo را در کیفِ خودش می‌زند و می‌فرستد.
۴) `admin.withdraw.decide` با `approve` و `tx_hash`. اگر نفرستاده (یا ارسال شکست خورد)، `reject` با دلیل
(مثلاً آدرسِ صرافی بدونِ memo)؛ از `processing` هم مجاز است و hold را آزاد می‌کند. مقدارِ `payout` را باید **بدونِ کم‌وکاست** بفرستد؛
دفتر همان را ثبت می‌کند.

## ۴. مدلِ تهدید: walletbot نفوذشده

رباتِ تلگرام بیشترین سطحِ حمله را دارد. فرض کنید کاملاً در کنترلِ مهاجم است (کلیدِ HMAC و NKeyش را
دارد).

**می‌تواند:**
- برای هر کاربرِ دلخواه، تا `P2P_DAILY_CAP_MINOR` (۵ TON) در روز، TON را بینِ **کیف‌های موجود** جابه‌جا کند
  (حداکثر ۲ TON در هر انتقال). گیرنده باید کیف داشته باشد، پس به شناسهٔ ساختگی نمی‌توان فرستاد؛ اما
  مهاجم می‌تواند کیفِ خودش را (با یک واریز) بسازد و به آن بفرستد. سقف **به‌ازای هر فرستنده** است، نه
  کل: با N قربانی تا ۵N TON در روز. سقفِ کل محدود به تعدادِ کاربرانِ دارای موجودی است.
- برای هر کاربر **درخواستِ برداشت** ثبت کند (به آدرسِ مهاجم)، تا `WITHDRAW_MAX_PENDING` در هر کاربر.
  این درخواست پول را hold می‌کند، یعنی موجودیِ قربانی را قفل می‌کند (DoS) ولی نمی‌فرستد.
- درخواستِ **pending**ِ هر کاربر را لغو کند (پول به همان کاربر برمی‌گردد). پس از claim نمی‌تواند.
- ریزِ حساب و فهرستِ برداشتِ هر کاربر را بخواند.
- موجودیِ هر party را بخواند (`balance`).

**نمی‌تواند:**
- برداشتی را تأیید کند: `admin.*` فقط `panel` (در NATS و در walletd). بدونِ تأییدِ اپراتور پولی
  از دفتر خارج نمی‌شود، و هیچ کلیدِ خصوصی/ارسالِ on-chain وجود ندارد.
- `transfer`، `pay`، `hold`، `capture`، `release` را بزند (NATS اجازهٔ publish نمی‌دهد؛ walletd هم
  صریحاً رد می‌کند، حتی با `DEBIT_POLICY` غلط). یعنی از خزانه، revenue، escrowِ ads برنمی‌دارد.
- به `chain:ton` چیزی بنویسد (فقط approve، و آن هم با trigger).
- CREDIT را بیرون ببرد یا انتقال دهد.
- holdِ برداشت را مستقیم capture/release کند: شناسهٔ `walletd:withdraw:N` فضایی است که
  `service_id` برابرِ `walletd` یا حاویِ `:` برای آن‌ها رد می‌شود (تست `TestNoCallerCanNameTheHoldsWalletdOwns`).
- از سقف عبور کند با retry یا هم‌زمانی (تست ۲۴ goroutine روی سقفِ ۵ TON: دقیقاً ۵ موفق).
- با دست‌کاریِ replay سقف را دوبار مصرف یا آزاد کند.

**می‌ماند (قبول‌شده):** مهاجمِ مسلط بر bot خسارتِ ≤ سقفِ روزانه × تعدادِ کاربرانِ دارای موجودی
دارد، و می‌تواند موجودیِ کاربران را با درخواست‌های برداشت موقتاً قفل کند. کاهش: پایش
(`p2p_daily_usage` و صفِ `pending`)، و کاهشِ `P2P_DAILY_CAP_MINOR`. چون P2P فقط بینِ کیف‌های موجود است،
جابه‌جایی همیشه درونِ همان دفتر می‌ماند و پولِ تازه نمی‌سازد.

## ۵. reconcilerِ creator

`creator/internal/tonwatch/reconcile.go`. پیش از این: «برداشتی نیست، پس چیزی کم نمی‌شود». حالا:

- `credited = −balance(chain:ton)` خودبه‌خود **خالص** است. هر payoutِ تأییدشده آن را کم می‌کند، پس
  برداشتی که اپراتور از آدرسِ واریز فرستاده و تأیید شده، shortfall کاذب نمی‌سازد.
- کارمزدِ شبکهٔ هر payout از کیفِ اپراتور کم می‌شود ولی در دفتر نیست. `tolerance` از
  `BASE + FEE × (واریزها + payoutهای تأییدشده)` می‌شود، نه فقط واریزها.
- اپراتور **اول claim می‌کند، بعد می‌فرستد، بعد hash را ثبت می‌کند**. در این فاصله زنجیره به‌اندازهٔ payout از دفتر کمتر است.
  reconciler مجموعِ payoutهای pending **و processing** را از `admin.withdraw.totals` می‌خواند (`pending_*` شاملِ processing است؛ `processing_*` زیرمجموعهٔ claim‌شده؛ payoutِ claim‌شده ممکن است همین حالا روی زنجیره باشد، پس تا approve در پوششِ «در راه» می‌ماند) (قبل از دفتر و زنجیره،
  تا تأییدی که بین خواندن‌ها می‌رسد فقط پوشش را بزرگ‌تر کند) و shortfall را فقط وقتی هشدار می‌دهد
  که `credited − onchain − pending > tolerance`.
- اپراتوری که **بدونِ درخواست** از آدرس پرداخت کرده هنوز دیده می‌شود: pending پوشش نمی‌دهد (تست
  `TestAPayoutWithNoLedgerEntryStillShows`). باقیِ پنهان‌شدنی: یک پرداختِ بدونِ ثبت، به‌اندازهٔ
  مجموعِ pending، تا تأییدِ درخواست‌ها پنهان می‌ماند؛ بعد از آن آشکار می‌شود.
- اگر `admin.withdraw.totals` در دسترس نباشد، مقایسه **بدونِ** پوشش ادامه می‌یابد (هشدار بیشتر، نه کمتر)
  و در `detail` ثبت می‌شود.
- `chain:ton` مثبت (یعنی بیش از آنچه زنجیره آورده بیرون رفته) دیگر «باگِ دفتر» نیست مگر payoutها آن را
  توضیح ندهند؛ توضیح می‌دهند → سطح **error** در لاگ و `detail`: «TON PAID OUT EXCEEDS TON RECEIVED».
  این همان ریسکِ شناخته‌شدهٔ پایین است.
- اگر اپراتور از کیفی غیر از آدرسِ واریز بپردازد، آدرسِ واریز کم نمی‌شود و reconciler `surplus`
  (warn) به‌اندازهٔ مجموعِ payoutها می‌بیند. فرضِ این طراحی: اپراتور از همان آدرسِ واریز می‌فرستد.

## ۶. تنظیمات

همه nanoton (۱ TON = `1000000000`). مقدار نامعتبر/ناامن walletd را بالا نمی‌آورد.

| env | پیش‌فرض | معنی |
|---|---|---|
| `P2P_DAILY_CAP_MINOR` | `5000000000` (۵ TON) | سقفِ مجموعِ ارسالیِ هر فرستنده در روزِ UTC |
| `P2P_MAX_PER_TRANSFER_MINOR` | `2000000000` (۲ TON) | سقفِ هر انتقال؛ نباید از سقفِ روزانه بیشتر باشد |
| `WITHDRAW_MIN_MINOR` | `1000000000` (۱ TON) | حداقلِ مبلغِ درخواست؛ باید از fee بیشتر باشد |
| `WITHDRAW_FEE_MINOR` | `50000000` (۰٫۰۵ TON) | کارمزدِ ثابت؛ کاربر `amount − fee` می‌گیرد؛ هنگامِ approve به revenue |
| `WITHDRAW_MAX_PENDING` | `1` | تعدادِ درخواستِ pending برای هر کاربر |
| `REVENUE_ACCOUNT` | `system:revenue` | فقط مسیرِ قدیمیِ `payapi`. کارمزدِ برداشت دیگر به آن نمی‌رود: به `system:revenue:TON` می‌رود، همان حسابی که `wallet.balance` برای party `system:revenue` می‌خواند (قبلاً به حسابِ لخت `system:revenue` می‌رفت و هیچ balance ای آن را نمی‌دید؛ devstack bot e2e پیدا کرد) |
| `ADMIN_SERVICES` | `panel` | سرویس‌هایی که صف را می‌بینند و تصمیم می‌گیرند |
| `TOTALS_SERVICES` | `panel,creator` | سرویس‌هایی که جمع‌ها را می‌خوانند |

`svc.v1.wallet.limits` همین مقادیرِ جدول را (به صورتِ Amount) برمی‌گرداند؛ ربات `WITHDRAW_FEE_MINOR`/`WITHDRAW_MIN_MINOR` ندارد و عددی را کپی نمی‌کند.

اگر `TRUSTED_SERVICES` تنظیم شده، `walletbot` و `panel` هم باید در آن باشند. migrationهای `0004`، `0005` و `0006` (outbox)
`0005` پیش از deploy با `psql` اجرا شوند (بخشِ README).

## ۶٫۱ اطلاع‌رسانی به کاربر (outbox)

walletd توکنِ تلگرام ندارد (STRUCTURE.md). وقتی اپراتور برداشتی را **تأیید** (`sent`) یا **ردّ** (`rejected`) می‌کند،
یک ردیف در `user_notices` (migration `0006`) **در همان تراکنشِ تصمیم** نوشته می‌شود: تصمیم نمی‌تواند
یادآورش را گم کند و تصمیمِ rollback‌شده یادآوری ندارد. برای لغوِ خودِ کاربر چیزی نوشته نمی‌شود؛
تکرارِ همان تصمیم (replay) هم چیزی اضافه نمی‌کند (`dedupe_key` یکتا: `withdraw_sent:<id>`).

`walletbot` هر `NOTICE_INTERVAL` (پیش‌فرض ۱۵ ثانیه) `notices.claim` می‌زند، پیام را می‌فرستد و `notices.ack` می‌دهد:
کاربری که ربات را block کرده (403) یا چتش نیست (400 chat not found) = `dead`؛ خطای شبکه، ۴۲۹ و ۵xx = `retry`.
بعد از ۱۰ بار تحویلِ ناموفق (`NoticeMaxAttempts`) ردیف `dead` می‌شود.

**ضمانت: حداقل یک‌بار (at-least-once).** اگر پراسس بین ارسالِ تلگرام و ack بمیرد، lease تمام می‌شود و همان پیام
دوباره می‌رود؛ یعنی کاربر به‌ندرت یک پیام را **دوبار** می‌بیند، ولی هرگز پیامی گم نمی‌شود. این معامله عمدی است
(دقیقاً‌یک‌بار با تلگرام ممکن نیست). متنِ «دلیل» آزادِ اپراتور است و در ربات escape می‌شود.

## ۷. ریسک‌های شناخته‌شده

1. **پولِ ساخته‌شده می‌تواند TONِ واقعی شود.** شارژِ کارت و دستی (و تأییدِ دستیِ method غیر `ton`) از
   `system:treasury:TON` می‌آید که منفی‌پذیر و بدونِ پشتوانهٔ زنجیره است (رجوع `TONWATCH.md` §13.7). یک
   برداشت، چنین موجودی را به TONِ واقعی روی زنجیره تبدیل می‌کند. **حل نشد و عمداً دست نخورد.** پوشش:
   تأییدِ اپراتور. اپراتور موظف است قبل از approve بداند موجودیِ آن کاربر از واریزِ واقعی آمده
   یا نه؛ reconciler نتیجهٔ جمعی را (`PAID OUT EXCEEDS RECEIVED`) نشان می‌دهد ولی جلو نمی‌گیرد.
2. کارمزدِ شبکه از کیفِ اپراتور کم می‌شود و در دفتر نیست؛ فقط در tolerance جذب می‌شود.
3. **اپراتوری که claim می‌کند و تمام نمی‌کند.** درخواستِ `processing` را کاربر نمی‌تواند لغو کند، پس اگر
   اپراتور claim کند و نه approve نه reject بزند، پولِ کاربر hold می‌ماند (و `WITHDRAW_MAX_PENDING` را
   اشغال می‌کند). دیده می‌شود: `admin.withdrawals?status=processing` با `claimed_by`/`claimed_at`، و
   `processing_count` در totals. پنل باید ردیف‌های قدیمیِ processing را برجسته کند. راه‌حل: همان
   اپراتور یا دیگری approve/reject می‌زند (reject از processing مجاز است). **ساعت‌شمارِ خودکار
   (انقضای claim) عمداً نیست**: reject خودکار می‌توانست پولی را که اپراتور فرستاده به کاربر برگرداند.
   (خطرِ قدیمیِ «لغوِ پس از ارسال = پرداختِ دوباره» با `processing` بسته شد.)
   باقیِ ریسک: اپراتور باید **پیش از ارسال** claim کند؛ اگر بدونِ claim بفرستد، کاربر هنوز می‌تواند
   لغو کند. پنل باید ارسال را بعد از «شروع پرداخت» نشان دهد، و reconciler چنین پرداختی را فقط
   به‌صورت shortfall (بدونِ پوشش) می‌بیند.
4. P2P گیرنده را فقط به «کیف دارد» محدود می‌کند، نه «مال کسی است که فرستنده فکر می‌کند».
5. تست‌های NATS واقعی با `nats-server` اجرا می‌شوند؛ روی ماشینی که نیست skip می‌شوند.
6. `creatorbot`/`adsbot` در walletd فقط صریحاً از subjectهای عمومیِ پول محروم‌اند؛ مجوزهای دیگرشان
   (creator/ads) در همان سرویس‌ها اعمال می‌شود، نه این‌جا.
