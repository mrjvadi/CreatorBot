# Earnings (bot page card; no own route) — overrides

> `pages/Earnings.tsx` (`EarningsCard`), shown inside `#/bots/<id>` only when `me.ads` is true and the ads service answers. **Could not capture the loaded state**: in the dev stack the ads service is down («nobody is serving svc.v1.ads.*»), so the only screenshots are the error state in `bot-desktop-fa-dark.png` and `bot-phone-fa-light.png`. The rest is audited from code.

## 1. Audit

| # | Problem | Evidence | Rule |
|---|---|---|---|
| 1 | Error state: raw service string in English and a **narrow** red box (bare notice in a grid cell) that overflows. | `bot-desktop-fa-dark.png` | `error-feedback`, `horizontal-scroll` |
| 2 | Card is a long block: a 3-line paragraph lead (≈ 230 chars) before any number; then 3 tiles, then a two-column area with category + payouts list. Key figure (what I earned) is not first. | code | `content-priority`, `line-length-control` |
| 3 | Unit/asset: `asset` taken from `earned_total.asset || accrued.asset || ''`; when empty the tile shows a bare «۰» without a unit. | code | `consistency` |
| 4 | Payout list: 10 rows of `day · amount · members · fee · pill` squeezed into one text line; on phone it wraps unpredictably. | code | `data table mobile` |
| 5 | Category block shows pill + rate + description + a note «ادمین تعیین می‌کند…» — four lines for one setting the user cannot change. | code | `progressive-disclosure` |
| 6 | Loading shows a skeleton card, error replaces the card — if the ads service is down the bot page ends with an alarming red box for something optional. | screenshots | `error-recovery` |

## 2. Redesign

### 2.1 Structure (inside the bot page, a card titled «درآمد از دکمه‌های پلتفرم»)
1. **Headline row**: «۱٫۲ TON» (28 tabular) labelled «تسویه‌شده تا امروز» + «۰٫۳ TON در انتظار» (muted, with tooltip «در تسویهٔ روزانهٔ بعدی پرداخت می‌شود») on one line; secondary stats «۴۲ نفر عضو شدند · ۳۰ نفر هنوز داخل کانال‌اند».
2. **How it works** — one sentence (≤ 2 lines) + «جزئیات» disclosure holding the long explanation, the free-plan share («در طرح رایگان ۷۰٪ درآمد برای شماست») and the category line.
3. **Category**: a single row «دستهٔ ربات: سینما — هر عضو ۸۰٪ قیمت اسپانسر» with an info icon; the "ask the admin" sentence becomes a tooltip/disclosure.
4. **Payouts**: `ResponsiveList` (last 10, «نمایش بیشتر»): day (relative / date), **net amount** bold, members count, status chip «پرداخت شد / در انتظار»; fee in the expanded row/tooltip («کارمزد پلتفرم ۰٫۱ TON»). Empty: «هنوز پرداختی انجام نشده؛ تسویه هر روز خودکار انجام می‌شود.»

### 2.2 States
- **Service down / not configured**: a quiet inline row «بخش درآمد الان در دسترس نیست» + «تلاش دوباره» (muted, not red, not full-width alarm) — it must not look like the bot is broken.
- **Loading**: 3 skeleton lines in the card.
- **Free vs paid**: free → show the share and the «sponsor main button» note; paid → show only if the owner enabled platform buttons, otherwise a one-line «برای کسب درآمد، دکمهٔ پلتفرم را در پنل ربات فعال کنید» link.
- **Zero**: headline «۰ TON» with the empty payouts message.

### 2.3 Phone vs desktop
Phone: collapsible card (summary row visible, chevron), payouts as stacked rows. Desktop: headline left, two small stats right, payouts as a 4-column table.

## 3. Acceptance
Shots with: ads service up (earned > 0, pending > 0, 12 payouts), zero earnings, free plan, service down. 390/1440 fa/en light/dark. Headline number visible without scrolling inside the card; no overflow in the down state; the down state does not use danger colour.
