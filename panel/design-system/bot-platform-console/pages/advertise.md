# «تبلیغ کردن» (`#/advertise`) — overrides

> `pages/Advertise.tsx`. Screenshots: `advertise-{phone,desktop}-fa-{light,dark}.png` — **only the error state** could be captured (ads service down in the dev stack: «nobody is serving svc.v1.ads.campaigns.mine»). List, form, fund dialog and empty state are audited from code.

## 1. Audit

| # | Problem | Evidence | Rule |
|---|---|---|---|
| 1 | Error shows a raw English service string, nothing else on the page (no retry, no explanation, page is otherwise empty). | `advertise-phone-fa-light.png` | `error-feedback`, `error-recovery` |
| 2 | Lead is a 3-line paragraph at 13px grey explaining the pricing model; «کمپین جدید» button sits under it on phone, far from it on desktop. | `advertise-phone-fa-light.png` | `visual-hierarchy`, `readable-font-size` |
| 3 | «New campaign» form opens **above** the list but inside a card with 4 fields in 2×2 grid; submit errors are toasts (disappear after 6s) not field errors. | `Advertise.tsx` | `form-labels`, `error-feedback` |
| 4 | Channel id must be typed as `-1001234567890`; the hint says to forward a post to @userinfobot — jargon and a big step for a normal advertiser. | code | `progressive-disclosure` |
| 5 | Campaign rows: title + state pill + one meta line with 3 clauses («budget … · spent … · left …», «joined · inside»), then «شارژ» ghost button, pause ghost, an icon-only trash with `title` only. Delete (end campaign) sits next to fund with equal weight; trash has no text label. | code | `destructive-nav-separation`, `aria-labels` |
| 6 | «موجودی قابل خرج» is a muted line at the very bottom, though funding needs it. | code | `content-priority` |
| 7 | The fund dialog is the generic Prompt (no balance shown, no validation text, no quick amounts). | code | `form-labels` |
| 8 | Campaign progress (spent of budget) is text only. | code | `data viz` (progress bar with value) |

## 2. Redesign

### 2.1 Structure
1. **PageHeader**: h1 «تبلیغ کردن», lead (≤ 2 lines) «کانال خود را در ربات‌های پلتفرم معرفی کنید. فقط برای عضوی که تا ۷ روز می‌ماند پول می‌دهید؛ باقی بودجه برمی‌گردد.»; «چطور حساب می‌شود؟» disclosure with the details. Primary **«کارزار جدید»** beside the title (desktop) / under it (phone). Beside it: balance chip «موجودی: ۴ TON» linking to the wallet.
2. **Campaign list** (`ResponsiveList`/cards): per campaign — title, state chip (در انتظار تأیید / فعال / متوقف / بودجه تمام شد / رد شد / پایان یافته), progress bar «۳۰٪ از بودجه خرج شده» (text value + bar, not colour alone), numbers «۴۲ عضو · ۳۰ نفر داخل» and price «۲ TON برای هر عضو».
   - Actions: primary contextual (**«افزایش بودجه»** when active/exhausted), secondary «توقف»/«ادامه», and **«پایان کارزار»** as danger text button last, **inside a `⋯` menu on phone**; always with a text label. Rejected: show the operator's reason as a danger line + «ساخت دوباره».
3. **New campaign** = panel at the **top** of the list (inline, not below), 3 grouped fields: «کانال» (invite link; id optional if the link can be resolved — product question), «عنوان کانال», «قیمت برای هر عضو» with suffix asset and a live estimate «با ۱۰ TON حدود ۵ عضو می‌گیرید». Errors under fields; submit «ارسال برای بررسی»; cancel. Success: panel closes, the new row (state «در انتظار تأیید») is highlighted with an info line «اپراتور بررسی می‌کند».
4. **Fund dialog**: shows wallet balance, field amount (suffix asset), quick chips, result «بودجهٔ جدید: …», button «افزودن به بودجه», disabled with reason if balance short + link to wallet.
5. **End dialog**: «کارزار همین حالا تمام می‌شود و بودجهٔ مصرف‌نشده (۱٫۵ TON) به کیف پول شما برمی‌گردد.» button «پایان کارزار».
6. **Empty**: EmptyState «هنوز کارزاری ندارید», «کانال خود را معرفی کنید؛ پس از تأیید اپراتور و پرداخت بودجه، اعضا از ربات‌های پلتفرم می‌آیند.» + «کارزار جدید».

### 2.2 States
Service down: inline `ErrorState` «بخش تبلیغات الان در دسترس نیست» + retry (not the raw string). Loading skeleton rows. Busy actions disable only their row. Pause/resume optimistic with undo toast.

### 2.3 Phone vs desktop
Phone: cards with progress bar, actions menu; form full-width. Desktop: table with columns (کارزار · وضعیت · بودجه/مصرف (bar) · اعضا · عملیات), form panel 2-column.

## 3. Acceptance
390/1440 fa/en light/dark: empty, form open with errors, 4 campaigns in each state, fund dialog with short balance, end dialog, service down. Primary action visible without scroll; destructive action never the first/most prominent; budget progress readable without colour.
