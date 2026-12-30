# Operator «مدیریت تبلیغات» (`#/admin/ads` + `/campaigns`, `/categories`, `/pricing`, `/settlements`) — overrides

> `AdminAds.tsx`. Screenshots: `admin-ads-*-{phone,desktop}-fa-{light,dark}.png` for all five routes — **all show only the error state** («nobody is serving svc.v1.ads.stats / settings / …»): the ads service is down in the dev stack, so overview tiles, sponsors list, category list, pricing form and the settlements table could not be captured. Everything about those states is audited from code.

## 1. Audit

| # | Problem | Evidence | Rule |
|---|---|---|---|
| 1 | Error = raw English service string in a notice; the page is otherwise blank (no tabs context either on the pricing route: the notice is the whole page, the `Tabs` are missing). | `admin-ads-pricing-desktop-fa-light.png`, `admin-ads-phone-fa-light.png` | `error-feedback`, `escape-routes` |
| 2 | **Sub-navigation looks like five primary buttons**: `Tabs` renders `.btn` links — the active one filled blue, others outlined — wrapping to two lines on phone. It is neither a tab bar nor a button group; it has no `aria-current`. | `admin-ads-phone-fa-light.png` | `navigation`, `primary-action`, `keyboard-nav` |
| 3 | Sidebar says «تبلیغات» for both the customer area and the operator area, and the operator ads area has its own 5-item tab row: a third nav level. | `admin-ads-pricing-desktop-fa-light.png` | `consistency` |
| 4 | Edit forms (sponsor, category) appear **below** the list, off-screen on phone (same defect as the domain section). | `AdminAds.tsx` code | `primary-action`, `progressive-disclosure` |
| 5 | Pricing page: three headings in one long card (Fee / Trust / Stay tiers), tiers as rows of raw inputs (`.lock` grid: number, unit select, %, «حذف»), `maxWidth:160` inline styles, all fields `className=ltr`, hints at 12.5px. No preview of what a tier means, no validation until save (toast). | code | `form-labels`, `error-feedback`, `visual-hierarchy` |
| 6 | Sponsors list rows: icon, title + pills (main sponsor/state), meta line with chat id code + price + advertiser + budget/spent/left + joined/inside, then up to four buttons (edit / approve / reject / pause / end) of mixed weights, the destructive trash icon-only. | code | `destructive-nav-separation`, `aria-labels`, `content-priority` |
| 7 | Categories: id shown as a Mono chip next to the title, rate hidden in the meta line, edit as ghost button; no sorting; `archived` pill. Rate must be 0–200 (toast on error). | code | `content-priority` |
| 8 | Settlements: wide table (day, bot, owner, members, gross?, fee, net, status + trust text with `whiteSpace:normal`) — horizontal overflow like the instances table; held rows need a decision (void/release) with no emphasis. | code | `horizontal-scroll`, `color-not-only` |
| 9 | Overview: 8 stat tiles (like admin overview) + a card with one «تسویه همین الان» primary button; settle runs money — no confirm, no result list. | code | `error-recovery`, `escape-routes` |

## 2. Redesign

### 2.1 Navigation
Sidebar entry renamed «مدیریت تبلیغات». Inside, a real **underline `Tabs`** component under the header (routed `<nav aria-label>` + `aria-current`): «نمای کلی · اسپانسرها · دسته‌های ربات · قیمت‌گذاری · پرداخت‌ها». Phone: horizontally scrollable, active tab auto-scrolled into view, edge fades, 48px height; no wrapping into two rows. Same header block on all five routes **including in the error state**.

### 2.2 Per route
- **Overview**: «نیاز به اقدام» row (held payouts N, pending advertiser campaigns N → links) then stats grouped «ترافیک» (اسپانسر فعال, ربات‌های دارای دکمه, اعضای داخل کانال, امروز عضو شدند) and «مالی» (پرداخت‌شده به صاحبان ربات, درآمد پلتفرم, در انتظار پرداخت (قبل از کارمزد)). Card «تسویهٔ روزانه»: one sentence + **secondary** button «تسویهٔ همین حالا» → Confirm showing how many bots/amount would be paid; result toast with count.
- **Sponsors (campaigns)**: PageHeader action **«اسپانسر جدید»**; the form opens as an **inline panel at the top** (focus first field). List via `ResponsiveList`: title + chips (اسپانسر اصلی ★ / state), channel id (Mono, copy), price per member, advertiser, **budget progress bar with text**, joined/inside. Actions: pending advertiser campaigns → primary «تأیید» + danger «رد»; own sponsors → «ویرایش»; active/paused → «توقف/ادامه»; «پایان» in the `⋯` menu with confirm. Filter chips: همه · در انتظار تأیید · فعال · متوقف.
- **Categories**: table/rows: title (+ id Mono small), **rate** as a prominent «۸۰٪» chip, number of bots, description (wraps), «ویرایش». «دستهٔ جدید» top inline panel; rate input with suffix «٪» and helper «بین ۰ تا ۲۰۰»; archived toggle as switch with label.
- **Pricing**: three clearly separate sections (not one card with stacked h2): «کارمزد» (fee %, free-plan share %), «اعتماد» (hold threshold), «پلکان ماندگاری» (tiers as a small editable table: ماندگاری · واحد · سهم؛ with a **live preview sentence** «عضوی که ≥ ۱ روز بماند ۱۰۰٪ قیمت را می‌آورد»; add/remove tier with 44px buttons; validation that tiers increase, shown inline). Sticky save bar (phone: above tab bar) with «ذخیرهٔ تغییرات» and unsaved-changes indicator; unit of account stated in the header.
- **Settlements** (payouts): filter chips «همه · پرداخت‌شده · در انتظار · نگه‌داشته · باطل»; rows: day · bot (title + owner Mono) · members · gross · fee · **net** (bold) · state chip; held rows show the **reasons as chips** (from `REASONS`, natural Persian) and actions «آزاد کردن» (primary) / «باطل کردن» (danger, with confirm). Phone: cards; no horizontal scroll.

### 2.3 States
Service down: inline `ErrorState` «بخش تبلیغات در دسترس نیست» + retry, under the tabs (tabs stay usable). Loading: skeleton per route. Empty: per-route EmptyState with an action where one exists (اسپانسر جدید / دستهٔ جدید) and none for payouts.

### 2.4 Phone vs desktop
Phone: tabs scroll, forms as full-width panels, tables as cards, sticky save bar. Desktop: tabs under header, two-column pricing (form left, preview/explanation right).

## 3. Acceptance
For each route at 390/1440, fa/en, light/dark: service down (tabs still shown), empty, populated (use a stubbed backend), form panel open with validation errors, destructive confirm. Tabs never wrap and never look like primary buttons; edit forms visible without scrolling past the list; held payouts obvious; settle requires confirmation.
