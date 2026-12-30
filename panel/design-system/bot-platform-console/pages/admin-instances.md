# Operator «ربات‌های کاربران» (`#/admin/instances`) — overrides

> `Admin.tsx` `AdminInstancesPage` (currently «نمونه‌ها»). Screenshots: `admin-instances-{phone,desktop}-fa-{light,dark}.png`, `admin-instances-{phone,desktop}-en-light.png`.

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | **The actions column is clipped**: the 8-column table is wider than the content (nowrap cells), so the last column («ادمین ربات تصمیم می‌گیرد» text and the lock button) is cut at the left edge with no visible scroll cue. The operator cannot reach «دسته» or «تنظیم دکمه‌ها» reliably. | `admin-instances-desktop-fa-light.png` | `horizontal-scroll`, `data table mobile` |
| 2 | Action text «ادمین ربات تصمیم می‌گیرد» (muted) is shown on every paid row instead of nothing; it is noise and the longest string in the table. | `admin-instances-desktop-fa-light.png` | `content-priority` |
| 3 | Columns: owner is `user:900000002` in a Mono box (full prefix), plan repeats product + plan + free pill, version `1.0.0` on its own column, «دکمه‌ها» shows a lock icon + digit with no header meaning. | `admin-instances-desktop-fa-light.png` | `visual-hierarchy`, `icon-context` |
| 4 | No search, no filter (health / plan / owner), no sort, no pagination; capped at 100 rows silently. | `Admin.tsx` | `data table mobile`, `virtualize-lists` |
| 5 | Phone list: title + handle, meta as one muted line with 4 items, health pill, an icon-only lock button (for free bots only) with just a `title`. The «category» action exists **only in the desktop table**. | `admin-instances-phone-fa-light.png` | `aria-labels`, `consistency` |
| 6 | Row actions open a generic Prompt with a free-text field («دسته»: type an id like `cinema`; «دکمه‌ها»: type a number 0–10) with no validation text and no list of valid categories. | code | `form-labels`, `error-feedback` |
| 7 | Empty state reuses the customer text «شما هنوز رباتی ندارید». | code | copy |
| 8 | Expiry shown as full date+time «انقضا: ۹ آذر ۱۴۰۵، ۱۲:۰۴». | `admin-instances-desktop-fa-light.png` | `content-priority` |

## 2. Redesign

### 2.1 Structure
1. **PageHeader**: h1 «ربات‌های کاربران», lead «همهٔ ربات‌هایی که روی پلتفرم اجاره شده‌اند.»
2. **Toolbar** (sticky under the header on desktop): search input «جستجو: نام، @نام‌کاربری یا شناسهٔ کاربر», filter chips «همه · سالم · مشکل‌دار · رایگان · رو به پایان», sort select (پایان اشتراک / تاریخ ساخت). Count «۱۲ ربات». Filters are URL params (deep-linkable from the overview).
3. **Table** (`ResponsiveList`), columns, no horizontal scroll at 1440: ربات (title + `@handle`) · مالک (id only, Mono, copy) · طرح (product · plan; free chip) · وضعیت (chip) · اشتراک (relative + date title; warn chip when ≤ 7 days) · دکمه‌ها (number, header «دکمهٔ پلتفرم», tooltip) · عملیات: `⋯` menu with «تنظیم دکمه‌ها» (free bots only; disabled item with reason for paid ones: «روی طرح پولی، صاحب ربات تصمیم می‌گیرد»), «تغییر دستهٔ تبلیغات» (when ads is up), «باز کردن صفحهٔ ربات».
   Version moves into the row detail (expand row) with created date, server, id (CopyField).
4. **Phone**: card rows: title + health chip, line 2 `@handle` · owner id · plan, line 3 expiry chip; `⋯` menu has the same actions (parity with desktop).
5. **Dialogs**: «تنظیم دکمه‌های پلتفرم» = stepper input 0–10 (number field with − / + 44px), current value shown, validation «عدد بین ۰ تا ۱۰»; «تغییر دسته» = **select of existing categories** (title + rate) instead of free-text id.
6. Paging: 50 per page with «بعدی/قبلی» and a count; no silent cap.

### 2.2 States
Loading skeleton rows; empty «ربات اجاره‌شده‌ای نیست» (no action), empty-filter «نتیجه‌ای پیدا نشد» + «پاک‌کردن فیلترها»; error inline with retry; row action busy → row dims, `aria-busy`.

### 2.3 Phone vs desktop
Described above; desktop keeps the table with wrapped cells and a sticky action column; phone has no horizontal scroll.

## 3. Acceptance
390/1440 fa/en light/dark: 0 rows; 2 rows; 60 rows (paging); filtered-to-empty; unhealthy row; dialog open for both actions with validation errors. The action menu is reachable on every row at 1440 without horizontal scroll; every row action exists on phone; no row action is icon-only without a label/tooltip.
