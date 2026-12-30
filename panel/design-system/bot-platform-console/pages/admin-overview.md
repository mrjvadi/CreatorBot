# Operator «نمای کلی» (`#/admin`) — overrides

> `Admin.tsx` `AdminOverviewPage`. Screenshots: `admin-overview-{phone,desktop}-fa-{light,dark}.png`.

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | Title «مدیریت پلتفرم» with lead «نمای کلی» — the page and its parent have the same weight/words; the lead says nothing. | `admin-overview-phone-fa-light.png` | `heading-hierarchy`, copy |
| 2 | Seven equal tiles in a grid; on phone an orphan tile sits alone in the last row; no order by urgency (unhealthy instances = 0 is the same size as capacity). | `admin-overview-phone-fa-light.png` | `visual-hierarchy`, `content-priority` |
| 3 | Tiles are not links: «شارژهای در انتظار», «نمونه‌های مشکل‌دار» are exactly what an operator must act on, but nothing leads to them. | `admin-overview-phone-fa-light.png` | `primary-action`, `escape-routes` |
| 4 | Zero values are rendered as «۰» in 28px bold in the same colour as real values; unhealthy = 0 is not reassuring (no green), unhealthy > 0 would not look alarming. | `admin-overview-phone-fa-light.png` | `color-not-only`, `state-clarity` |
| 5 | Capacity «۵ / ۲ استفاده‌شده» is two separate numbers; no bar. | `admin-overview-phone-fa-light.png` | `data viz` (show ratio) |
| 6 | Desktop: grid of auto-fill 180px tiles leaves the right half empty at 1440. | `admin-overview-desktop-fa-light.png` | `container-width` |
| 7 | No refresh, no «last updated»; stale numbers cannot be told from fresh. | code | `loading-states` |

## 2. Redesign

### 2.1 Structure
1. **PageHeader**: h1 «نمای کلی», lead «وضعیت پلتفرم در یک نگاه», right side: «آخرین به‌روزرسانی ۱۴:۰۵» + icon button «تازه‌سازی» (auto-refresh every 30s, polite).
2. **«نیاز به اقدام»** row (top, only if any > 0, else a single ok line «همه‌چیز مرتب است» with check): cards that are links — «شارژهای در انتظار ۳» → `#/admin/topups`, «ربات‌های مشکل‌دار ۱» → `#/admin/instances?health=unhealthy`, «پرداخت‌های نگه‌داشته ۲» → ads payouts (when held > 0), servers draining. Warn/danger chip colour + icon + number.
3. **«وضعیت»** tile grid (2 cols phone / 4 cols desktop), each tile a link: ربات‌های روشن (۲ از ۲ + bar), مشتریان, خریدهای امروز (+ ۷ روز), ظرفیت سرورها (**bar** «۲ از ۵ جا پر است»), سرورها (+ «۱ در حال تخلیه»). No orphan: tiles count is even on phone (or last tile spans 2).
4. **Ads summary** link card «تبلیغات» (if ads is up): paid today, pending payouts → `#/admin/ads`.

### 2.2 States
Loading: skeleton with same grid. Error: `ErrorState` + retry. Zero data: tiles show «۰» muted, with no alarm; an «نیاز به اقدام» zero state is ok-green with icon.

### 2.3 Phone vs desktop
Phone: action list first (stacked full-width), then 2-col tiles. Desktop: actions row of up to 4 cards, tiles 4×2.

## 3. Acceptance
390/1440 fa/en light/dark with: all zero, 3 pending top-ups + 1 unhealthy, ads down. Operator sees pending top-ups within the first screen and can open them in one tap; no orphan tile; capacity shown as bar; numbers tabular.
