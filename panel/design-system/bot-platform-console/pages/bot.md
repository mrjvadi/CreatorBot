# Bot page (`#/bots/<instance>`), excluding «آدرس و دامنه» — overrides

> `pages/Bot.tsx` (header, tiles, subscription, platform buttons, earnings placement). The domain section already has `bot-domains.md`; the earnings card has `earnings.md`.
> Screenshots: `bot-{phone,desktop}-fa-{light,dark}.png`.

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | Page is a stack of **seven** equal-weight boxes (4 tiles, subscription, platform buttons, domain, earnings). No hierarchy: nothing says "this bot is fine" or "renew soon". | `bot-phone-fa-light.png` | `visual-hierarchy`, `content-priority` |
| 2 | The four stat tiles repeat information shown elsewhere: «وضعیت» (the page already has a banner for starting/unhealthy), «پلن» (again in the subscription card), «نسخه», «تمدیدها ۰». The «پلن» tile wraps «Uploader dev» to two lines at 28px and shows «TON ۱» with the unit on the wrong side. | `bot-phone-fa-light.png` | `number-tabular`, `font-scale` |
| 3 | The most useful fact (time left) is a grey sentence inside a card: «انقضا: ۹ آذر ۱۴۰۵، ۱۲:۰۴». | `bot-phone-fa-light.png` | `content-priority` |
| 4 | «تمدید با TON ۱» is a blue primary button in the middle of the page, equal to the header «باز کردن پنل مدیریت» button: two primaries. | `bot-phone-fa-light.png` | `primary-action` |
| 5 | «دکمه‌های پلتفرم» card is internal jargon («این ربات پلن پولی دارد: پلتفرم فقط با اجازهٔ شما دکمه می‌گذارد…»), 13px grey, and ends with a raw `inst:pur_…` id in a bordered code box (no copy). | `bot-phone-fa-light.png` | `readable-font-size`, `progressive-disclosure`, `long-token-wrapping` |
| 6 | Desktop: cards of unequal height in a 2-col grid (`.card + .card` margin shifts the second one down 16px); header action far from title. | `bot-desktop-fa-dark.png` | `elevation-consistent`, `spacing-scale` |
| 7 | Page-level error from the earnings service renders as a **narrow** red box whose text overflows (notice is a bare grid cell), at the very bottom, showing «nobody is serving svc.v1.ads.categories». | `bot-desktop-fa-dark.png`, `bot-phone-fa-light.png` | `error-feedback`, `horizontal-scroll` |
| 8 | Breadcrumb shows «@devstack_bot» (Latin handle) while the h1 shows the title; on phone the trail takes a line plus the h1 plus `@handle` again (3 lines of identity). | `bot-phone-fa-light.png` | `visual-hierarchy` |
| 9 | Dark: «اخطار» olive banner and warn text low-contrast; tiles blend with background. | `bot-desktop-fa-dark.png` | `color-dark-mode` |
| 10 | No danger zone at all (cancel / stop) — either absent by design or hidden; users who want to stop auto-renew have no entry. (Product question; flag to the owner.) | code | `destructive-nav-separation` |

## 2. Redesign

### 2.1 Structure (top to bottom)
1. **Back + header**: phone: back link «‹ ربات‌های من» (44px) then h1 = bot title, below it `@username` Mono + status chip + product/plan text. Desktop: breadcrumb above. Header action: **«باز کردن پنل ربات»** (secondary with external icon) — disabled with reason when the bot is not ready. (Primary on this page is «تمدید», see 3.)
2. **Status banner** (only when needed): starting → info notice with spinner and live region; unhealthy → danger notice with human reason + «تلاش دوباره»/«با پشتیبانی تماس بگیرید» action; update available → info notice «نسخهٔ x آماده است — با تمدید به‌روز می‌شود». Max one banner; full content width.
3. **Overview card** (one card, 2×2 definition grid, replaces four tiles): «طرح» (name + price per term) · «پایان اشتراک» (relative «۳۰ روز دیگر» + absolute date under it) · «نسخه» (Mono) · «ساخته‌شده» (date) · «تمدید» count. Values 18/600; labels 14 muted. Phone: single column of label/value rows (no 2×2 tiles).
4. **Subscription** (inside the overview card, bottom): progress bar of the term used (e.g. 12 of 30 days) with text, then the **primary button «تمدید برای ۱ TON»** (renewable) or muted «این طرح تمدید نمی‌شود». Renew text: «تمدید ۳۰ روزه و به‌روزرسانی به نسخهٔ ۱٫۰٫۰». Confirm dialog states price, new end date and that money is taken from the wallet balance (show balance; if insufficient show «موجودی کافی نیست — شارژ کیف پول» link instead of the primary).
5. **Address & domain** — owned by `bot-domains.md`; sits here between 4 and 6; spacing 24 above.
6. **Platform buttons** (rename «دکمه‌های عضویت پلتفرم»): short plain explanation (≤ 2 lines) + status row «۰ از ۰ دکمه فعال». Details (slots list, free-plan sponsor note) behind a «جزئیات» disclosure. Instance id moves to a «اطلاعات فنی» disclosure with a CopyField (instance id, server, created). 
7. **Earnings** (when ads service available): see `earnings.md`; collapsible on phone (summary row: «درآمد: ۱٫۲ TON تسویه‌شده · ۰٫۳ در انتظار», chevron).

### 2.2 States
- **Loading**: skeleton shaped like header + overview card + two sections.
- **Error** (bot not found / forbidden): `ErrorState` «این ربات پیدا نشد» + «بازگشت به ربات‌ها».
- **Starting**: banner + polling (already exists); renew disabled while starting.
- **In grace**: warn banner at top «مهلت تمدید تا ۳ آذر؛ بعد از آن ربات خاموش می‌شود» and the renew button is the only primary on screen.
- **Expired**: danger banner, renew still available, panel button disabled.
- **Section failure** (domains / earnings fail to load): the error is **inside its own section** (full-width inline `ErrorState` with retry), never a bare notice at the page bottom.

### 2.3 Phone vs desktop
Phone: single column, order = header, banner, overview+renew, domain, platform buttons, earnings; sticky renew bar only when in grace/expired. Desktop: 12-col grid: left 8 cols = overview/subscription + domain; right 4 cols (sticky) = platform buttons + technical info. Equal-height rows via `align-items:stretch`.

### 2.4 Copy
«اشتراک» → «اشتراک و تمدید»; «پلن» → «طرح»; «شناسهٔ نمونه» → «شناسهٔ ربات»; «دکمه‌های پلتفرم» → «دکمه‌های عضویت پلتفرم».

## 3. Acceptance
Shots (390/1440, fa/en, light/dark) for: healthy paid, free plan, starting, unhealthy, in grace, expired, non-renewable, insufficient balance in renew dialog, earnings service down. Exactly one primary button visible without scrolling; time-left readable in under 2s; no tile that wraps mid-name; no overflowing notice; error of one section does not push other sections.
