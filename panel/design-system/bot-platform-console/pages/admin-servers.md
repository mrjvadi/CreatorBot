# Operator «سرورها» (`#/admin/servers`) — overrides

> `Admin.tsx` `AdminServersPage`. Screenshots: `admin-servers-{phone,desktop}-fa-{light,dark}.png`.

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | A server is shown as a **stat tile**: id as a muted label, «۲ / ۵» as a huge number, a bar, and one run-on line «حافظهٔ آزاد: ۸۳۲ MB · آخرین گزارش: ۹ آبان ۱۴۰۵، ۱۷:۲۵» that wraps oddly (label and value separated by the middle dot). | `admin-servers-desktop-fa-dark.png` | `visual-hierarchy`, `whitespace-balance` |
| 2 | Single server leaves 4/5 of the 1440 page empty; with many servers the grid is unsorted. | `admin-servers-desktop-fa-dark.png` | `container-width` |
| 3 | Health of the server (heartbeat freshness) is not shown: «آخرین گزارش» is an absolute date, nothing says "stale" or "offline"; draining is the only status. | code | `color-not-only`, `state-clarity` |
| 4 | The capacity bar has no label or numeric alt (the numbers are elsewhere), fill direction mirrors in RTL which is correct but unlabeled. | `admin-servers-desktop-fa-dark.png` | `aria-labels`, `data viz` |
| 5 | No actions (drain / resume) — read-only; if the operator must drain servers it happens elsewhere (product question). | code | — |
| 6 | RAM «۸۳۲ MB» English unit and Latin letters inside Persian text. | `admin-servers-desktop-fa-dark.png` | copy |

## 2. Redesign
1. **PageHeader**: h1 «سرورها», lead «ماشین‌هایی که ربات‌ها روی آن‌ها اجرا می‌شوند.» + summary chip «۱ سرور · ۲ از ۵ جا پر».
2. **Server list** (`ResponsiveList`, rows not tiles): name (Mono `dev1`) + region chip + status chip (**فعال** green / **در حال تخلیه** warn / **قطع** danger when last report is older than 2 min, text from `last_seen`), capacity bar with text «۲ از ۵ ربات» (bar has `role=progressbar` + `aria-valuenow`), free memory «۸۳۲ مگابایت آزاد» (+ small bar), last report relative «۳ دقیقه پیش» (absolute in `title`).
3. Sorted: problems first (قطع, تخلیه), then by fill ratio.
4. Row detail: instances on this server (count, link to `#/admin/instances?server=dev1`).
5. Empty: «هنوز هیچ سروری گزارش نداده است» + a muted explanation of how a server joins (the agent must report); no CTA.

### 2.2 States
Loading skeleton rows; error inline; stale heartbeat visually distinct (danger chip + muted row); auto-refresh 30s.

### 2.3 Phone vs desktop
Phone: one card per server (name+status, bar, two meta lines). Desktop: table with columns نام · وضعیت · ظرفیت (bar) · حافظه · آخرین گزارش, full width.

## 3. Acceptance
390/1440 fa/en light/dark: 1 server healthy, 3 servers (one draining, one stale/offline, one full), 0 servers. Status never conveyed by colour alone; units natural Persian; bar has text; row count scales without blank half-page.
