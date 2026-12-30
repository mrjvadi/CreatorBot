# «خریدها» (`#/purchases`) — overrides

> `pages/Purchases.tsx` (also exports `PurchaseList`, reused by admin purchases). Screenshots: `purchases-{phone,desktop}-fa-{light,dark}.png`.

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | Phone row: «devstack uploader · Uploader dev» as title, then «۹ آبان ۱۴۰۵، ۱۲:۰۴ · جدید · TON ۱» as one grey line: kind «جدید» (new) is ambiguous, price unit reversed, date has a time nobody needs, and the status chip is on the far side. | `purchases-phone-fa-light.png` | `content-priority`, `number-tabular` |
| 2 | Two separate implementations (table ≥ 960px, list < 960px) with different content (list omits product, table omits nothing). | `PurchaseList` code | `data table mobile` (one source) |
| 3 | Desktop table is fine but flat: price left-aligned in fa, columns evenly spaced, status chip small, no row link to the bot, no sorting/filter. | `admin-purchases-desktop-fa-dark.png` | `visual-hierarchy`, `number-tabular` |
| 4 | Empty state is the generic card; page lead «هر چیزی که خریده یا تمدید کرده‌اید.» says what it is, not what to do. | code | `empty-states` |
| 5 | A failed/refused purchase shows the raw `failure` string in grey under the pill (English codes possible). | code | `error-feedback` |
| 6 | The page is reached from the 2nd level («بیشتر») on phone. | `more-phone-fa-light.png` | `navigation` (see shell.md: now a tab) |

## 2. Redesign

### 2.1 Structure
1. **PageHeader**: h1 «خریدها», lead «سابقهٔ خرید و تمدیدهای شما.» No action.
2. **Filter row** (only when > 5 items): segmented «همه · موفق · ناموفق · در حال انجام» + (desktop) a search by bot name.
3. **List** via `ResponsiveList`:
   - Desktop columns: تاریخ (date only, `title` full) · ربات (title + `@handle` Mono; row links to `#/bots/<id>`) · شرح («خرید جدید» / «تمدید» + طرح) · مبلغ (end-aligned, tabular, `۱ TON`) · وضعیت (chip).
   - Phone row: line 1 = bot title + status chip; line 2 = «تمدید · طرح پایه» · «۹ آبان» · **«۱ TON»** (bold). Whole row is a link.
   - Kind text: **«خرید جدید»** / **«تمدید»**.
4. **Row detail** for failed/refused: a human sentence from a failure-code map («موجودی کافی نبود — پولی کم نشد»), plus a «تلاش دوباره» link to `#/new`/the bot page. Raw codes only in a disclosure.
5. **Group by month** headers on phone when > 10 rows («آبان ۱۴۰۵»).
6. Empty: EmptyState «هنوز خریدی نکرده‌اید» + «ساخت ربات».

### 2.3 States
Loading: list skeleton; error: `ErrorState`; in-progress purchases show a spinner chip and the page auto-refreshes every 5s while any are `requested/held/provisioning`.

### 2.4 Phone vs desktop
Same data; table ↔ card-rows through the shared component. Totals line at the bottom desktop only: «جمع خریدهای موفق: …».

## 3. Acceptance
390/1440, fa/en, light/dark: empty, 3 mixed states (completed / refused / provisioning), 30 rows (month groups). No horizontal scroll; amounts end-aligned and tabular on desktop; kind readable; failed rows explain themselves; row link focus ring.
