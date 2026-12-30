# «ربات‌های من» (`#/`, Bots list) — overrides

> `pages/Bots.tsx`. Screenshots: `bots-{phone,desktop}-fa-{light,dark}.png`, `bots-{phone,desktop}-en-light.png`.

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | Desktop: the single card occupies ~1/3 of the row, the rest is blank; «ربات جدید» is stranded at the far left, a full screen-width from the title. The page looks empty and unbalanced. | `bots-desktop-fa-light.png` | `visual-hierarchy`, `whitespace-balance`, `container-width` |
| 2 | Two filled-blue/outlined buttons per card («جزئیات», «مدیریت») compete; both are the same weight, and «مدیریت» is an external hop to another panel with the same visual weight as the in-app page. Which is primary? | `bots-phone-fa-light.png` | `primary-action` |
| 3 | Card shows expiry as «انقضا: ۹ آذر ۱۴۰۵، ۱۲:۰۴» — a clock time nobody needs; no urgency colour when near expiry or in grace. | `bots-phone-fa-light.png` | `content-priority`, `color-not-only` |
| 4 | The whole card is not a link; the small «جزئیات» is the only way into the bot (target ≈ 38px). | `bots-phone-fa-light.png` | `touch-target-size`, `fitts` (large targets) |
| 5 | «ربات جدید» appears twice on phone (header button + tab bar). | `bots-phone-fa-light.png` | `consistency` |
| 6 | Update-available hint is a 13px grey line; plan/product pill duplicates the title meaning; `Uploader` chip is visually the same as «رایگان». | `bots-phone-en-light.png` | `compact-label-overflow` |
| 7 | Loading = generic grey card; error = raw string notice; empty state is a card with a faded icon. | `components.md` | `progressive-loading`, `empty-states` |
| 8 | Phone en/fa parity OK, but `Details ›` chevron semantics and `Manage` icon are decorative duplicates of text. | `bots-phone-en-light.png` | `icon-context` |

## 2. Redesign

### 2.1 Structure
1. **PageHeader**: h1 «ربات‌های من», lead «رباتی که اجاره کرده‌اید را از اینجا مدیریت می‌کنید.», primary action **«ربات جدید»** next to the title (desktop) / full-width under it (phone). With ≥ 1 bot the header also shows a count: «۲ ربات · ۱ مشکل‌دار» (chip, danger only when > 0).
2. **Summary strip (≥ 3 bots only)**: filter chips «همه · سالم · نیازمند توجه · رو به پایان» (single-select, 44px), so a user with many bots finds the one in trouble.
3. **Bot list** — on phone a vertical stack, on desktop a **two/three-column card grid** (`repeat(auto-fill,minmax(320px,1fr))`, max 3) so one bot never leaves 2/3 blank; a single bot card is `max-width: 480px` and followed by a quiet «ربات جدید» helper card (dashed border, + icon) so the page reads as a launchpad, not an empty room.
4. **Bot card** (whole card is the link to `#/bots/<id>`, hover raises border to `--accent`; one explicit `aria-label` «باز کردن <name>»):
   - Row 1: avatar · title (18/600, wraps to 2 lines, no ellipsis) · `@username` Mono LTR under it · status chip at inline-end (icon+text: سالم / در حال راه‌اندازی / مشکل دارد / متوقف).
   - Row 2: product + plan as plain text «Uploader · طرح پایه» (no chips), «رایگان» chip only if free.
   - Row 3: **expiry as relative text**: «۳۰ روز دیگر تمام می‌شود» (muted); ≤ 7 days → warn chip «۵ روز مانده — تمدید»; in grace → warn «در مهلت تمدید تا ۳ آذر»; expired → danger «تمام شده».
   - Row 4 (one button): «باز کردن پنل ربات» as **secondary** button with external-link icon (opens the product panel) — only when `ready`; otherwise muted «پنل پس از روشن شدن ربات باز می‌شود». The primary action of the page is «ربات جدید», so the card needs no blue fill.
   - Update available: a small info chip «نسخهٔ ۱٫۲ آماده است» in row 2, not a separate sentence.
5. **Empty state** (`first-use`): icon bot in soft circle, «هنوز رباتی ندارید», «در چند دقیقه یک ربات بسازید: محصول را انتخاب کنید، توکن را از @BotFather بگذارید، تمام.», primary «ساخت اولین ربات». Phone: the tab bar no longer has «ربات جدید», so this CTA is the entry.

### 2.2 States
- **Loading**: 3 skeleton cards with the same height as real cards.
- **Error**: `ErrorState` «فهرست ربات‌ها بارگذاری نشد» + «تلاش دوباره».
- **Starting bot**: chip with spinner + live region «ربات در حال راه‌اندازی است»; the page polls (as the bot page does) every 4s while any bot is `starting`.
- **Unhealthy**: chip danger + card border `--danger` 1px; sorted first.
- **Many bots (> 12)**: simple paging («نمایش بیشتر»), no virtualisation needed.

### 2.3 Phone vs desktop
Phone: single column, card padding 16, header action full width, no filters unless ≥ 3 bots. Desktop: grid, header action beside the title, hover states.

## 3. Acceptance
390×844 + 1440×900, fa/en, light/dark, states: 0 bots, 1 healthy, 3 mixed (starting / unhealthy / expires in 5 days), 1 in grace, loading, error. Whole card clickable with visible focus ring; only one primary (header) button on the page; no blank two-thirds at 1440; expiry shows relative time and a coloured chip with text; no horizontal scroll.
