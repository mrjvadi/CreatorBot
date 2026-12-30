# Uploader panel «آپلود کاربران» (`#/uploads`, products/uploader) — overrides

> `products/uploader/web/src/pages/uploads/`. Follows MASTER.md (Persian-first, Vazirmatn, tokens from the uploader's own `styles.css`; its colour variables stand in for the master's). Skill used: ui-ux-pro-max (rules cited below: `ux` domain search "approval queue destructive confirm reject" for confirm/feedback; Quick Reference §1 accessibility, §2 touch, §5 layout, §8 forms/feedback, §9 navigation). Backend and API: `docs/lane-h.md`.

## 1. Audit (what we start from)

| # | Finding | Evidence | Rule |
|---|---|---|---|
| 1 | The bot already shows each request with Approve / Reject / Preview buttons in an admin chat; the panel has nothing. Above 20 waiting requests the bot stops pinging, so **the panel is the only place a flood can be worked through**. | `docs/lane-h.md` "Pings" | `content-priority` |
| 2 | The nearest queue in the panel (`pages/payments/Queue.tsx`) puts Confirm and Reject side by side with equal weight, and Reject asks a yes/no with no reason. Here Reject has a reason and is final (the file is deleted), so the confirm must say so plainly. | `Queue.tsx` | `confirmation-dialogs`, `destructive-emphasis`, `error-clarity` |
| 3 | A queue that is never read is the risk (illegal content is reported against the renter's token). The page must make "look at the file" the first action and must not offer a shortcut: **no bulk approve, no select-all, no keyboard shortcut that approves**. | D-03b | `primary-action` |
| 4 | Turning the feature on changes the renter's legal exposure; a plain switch (as every other setting uses) would be one accidental tap. | `docs/lane-h.md` | `confirmation-dialogs`, `progressive-disclosure` |
| 5 | After a decision the row disappears; with a keyboard or screen reader focus would fall back to `<body>`. | general | `focus-management`, `contextual-live-badge-updates` |
| 6 | Dates elsewhere go through `Intl` and a browser date input shows mm/dd/yyyy to the owner. | `lib.tsx` `when()` | owner rule |
| 7 | `call()` throws only the `error` sentence; this page needs the stable `reason` (and the `request` of `already_decided`), so it has its own thin wrapper in `api/uploads.ts`. | `api/core.ts` | `error-recovery` |

## 2. Layout

Page header: h1 «آپلود کاربران», one-line purpose. Three section tabs (`role=tablist`, 44 px high, horizontally scrollable on a phone), each only for the admin who holds its permission: «صف بررسی» (+ warn pill with the waiting count) · «تنظیمات» · «کاربران مسدود». If the admin holds none: warn Notice.

### 2.1 Queue (`codes`)
- Status segmented tabs: «در انتظار» · «تأیید شده» · «رد شده». The pending tab carries the total (`pending_total`).
- Uploads off (`enabled=false`): warn Notice at the top «آپلود کاربران خاموش است. کاربران نمی‌توانند فایل بفرستند؛ درخواست‌های قبلی همچنان در صف می‌مانند.» with a button to the settings tab (settings-permission admins) or a sentence to ask the owner (others). The list stays visible below.
- Pending tab hint (muted line): «پیش از تأیید، فایل را با «ارسال به من» ببینید. تأیید گروهی وجود ندارد.»
- **Row (card)**, newest first:
  1. head: kind icon + kind label · size (LTR, tabular) · age «۲ ساعت پیش» (title = Jalali date and time); status pill on history tabs.
  2. who: name (or muted «بدون نام»), `@username` (LTR isolate) when present, the numeric id (mono, copyable by selection).
  3. caption: up to 3 lines, «نمایش کامل» toggle when longer; `overflow-wrap:anywhere`.
  4. foreign token: warn Notice inside the row «این فایل با توکن دیگری فرستاده شده و قابل ارسال نیست. تأیید ممکن نیست؛ فقط می‌توانید آن را رد کنید.» — Approve is `disabled` with `aria-describedby` pointing at that sentence (not just greyed).
  5. actions: «ارسال به من» (secondary), «تأیید» (the only primary), «رد» (danger outline, pushed to the opposite end so it is never next to Approve by accident). ≥44 px; on a phone the three stack as a 2-line wrap with Approve full width. While one row is busy only that row's buttons disable.
  History rows replace the actions: approved → «کد ساخته‌شده» link to `#/codes/<slug>` + «توسط <id>» + Jalali date; rejected → reason label + who/when (no preview: file is gone). Approved rows still allow «ارسال به من» (`can_preview`).
- «بیشتر» button loads the next page via `next`; it shows a busy state; hidden when `next` is empty.
- **After a decision**: the row leaves the list, `pending_total` drops, focus moves to the same-position row (its card, `tabIndex=-1`) or, if none, to the list's heading. A result strip (`role=status`) appears above the list: approve → «تأیید شد. کد «slug» ساخته شد.» + link «دیدن کد»; soft warnings as `warn` lines under it («فرستنده خبردار نشد…», «نسخهٔ کانال ذخیره ساخته نشد…»). A short toast repeats the headline (`toast-dismiss` 3 s). The strip stays until the next action or dismissed.
- Errors: `already_decided` → reload list, error-toned toast «همین الان {who} این درخواست را {وضعیت} کرد.» (who = decided_by id); `blocked` → warn Notice in the strip: «ربات نمی‌تواند به شما پیام بدهد. ربات را در تلگرام باز کنید، دکمهٔ شروع را بزنید و دوباره امتحان کنید.»; `gone` → «فایل پس از رد حذف شده است.»; `wrong_token`; `not_found` (reload); `send_failed`/others → message + the row stays.
- Empty (pending): ok-tone Empty «صف خالی است» + muted line; other tabs: «موردی نیست». Loading: Skeleton. Load error: Notice + «تلاش دوباره».

### 2.2 Reject dialog (native `<dialog>`, focus-trapped, Escape closes)
Title «این فایل رد شود؟»; summary line (kind, size, who); `select` «دلیل (به فرستنده گفته می‌شود)» with بدون دلیل · هرزنامه · نامناسب · تکراری · سایر; danger paragraph in plain fa: «رد کردن نهایی است: فایل از ربات حذف می‌شود و دیگر قابل تأیید نیست. اگر اشتباه بوده، فرستنده باید فایل را دوباره بفرستد. سهمیهٔ آن روز او هم برنمی‌گردد.» Buttons: «انصراف» (default focus) · «رد و حذف فایل» (danger). On close without confirming focus returns to the row's Reject button.

### 2.3 Settings (`settings`)
Card 1: the switch «دریافت فایل از کاربران» (state pill روشن/خاموش) with a hint. Turning **off** applies at once (toast). Turning **on** opens the warning dialog, never saves on the toggle itself: title «دریافت فایل از کاربران روشن شود؟»; body (warn-toned list): هر کسی می‌تواند از راه ربات شما فایل بفرستد · اگر فایلی غیرقانونی باشد، توکن ربات شما گزارش می‌شود، نه توکن فرستنده · پس هر فایل باید پیش از تأیید دیده شود (تأیید خودکار وجود ندارد). Confirm button «می‌فهمم، روشن کن» (danger tone), cancel default focus.
Card 2: two number fields «سقف ارسال روزانه برای هر نفر» (1–100) and «حداکثر حجم هر فایل (مگابایت)» (1–2000) with visible labels, the bounds as helper text (from the API, not hard-coded), inline error below the field on blur, «ذخیره» disabled while unchanged/invalid. Line: «صف حداکثر {queue_max} درخواست دارد؛ پس از آن ارسال تازه پذیرفته نمی‌شود.» Day boundary note: «روز بر پایهٔ ساعت جهانی (UTC) حساب می‌شود.»

### 2.4 Bans (`users`)
Lead: «مسدود شدن فقط ارسال فایل را می‌بندد. کاربر همچنان از ربات استفاده می‌کند و درخواست‌های در انتظارش دست‌نخورده می‌ماند.» Add form: «شناسهٔ عددی تلگرام» (numeric, `inputmode=numeric`, positive integer validation) + «دلیل (اختیاری)» (≤200, counter), button «مسدود کردن». List rows: id, reason, by whom, Jalali date, «برداشتن مسدودی» (confirm dialog: «کاربر دوباره می‌تواند فایل بفرستد.»). Empty: «کسی مسدود نشده است.» 404 on delete → reload and say it was already removed.

## 3. Responsive
Mobile-first, one column of cards at every width; max content width from the shell. Nothing is a wide table: bans and queue use cards so `scrollWidth == clientWidth` at 390 px. Tabs scroll horizontally inside their own strip. Long names/captions/IDs `overflow-wrap:anywhere`; `@username`/ids are `<bdi dir=ltr>`.

## 4. Language and dates
No Latin words in fa strings (units: مگابایت، کیلوبایت، بایت؛ «شروع» for Telegram's start button). Dates: Jalali through `web/src/jalali.ts` (`toJalali`), month names from `JALALI_MONTHS`, Persian digits; English shows `Intl` medium date. Relative age via `Intl.RelativeTimeFormat(currentLocale)`.

## 5. Motion and a11y
Row removal and strip appearance use a ≤180 ms opacity transition, off under `prefers-reduced-motion`. Focus rings from the shell. Pills carry text, never colour alone. The waiting count is announced in the strip (`role=status`), not by moving focus.

## 6. Acceptance
390×844 and 1440×900 · fa/en · light/dark: pending list (long caption, no-name row, foreign-token row) · reject dialog · enable warning · settings · bans (list, empty) · queue empty · uploads off · approved/rejected tabs. No horizontal overflow at 390; no Latin words in fa; focus visible and moves after a decision.
