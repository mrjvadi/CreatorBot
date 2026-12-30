# App shell — sidebar, top bar, tab bar, page header, global states — overrides

> **PROJECT:** Bot Platform Console · **Scope:** `App.tsx` (Shell, Root, Routes), shell part of `styles.css`.
> Rules here override `MASTER.md` for the shell. Screenshots live in `scratchpad/audit/` (named `<page>-<phone|desktop>-<fa|en>-<light|dark>.png`).
> Guidance on RTL layout and the theme switch had no skill-database match (`rtl`, `theme toggle`, `dark mode` returned 0 results); those points are labelled *general guidance*.

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | Customer nav and operator nav live in one list with **identical labels** («خریدها» ×2, «تبلیغات» ×2). A user cannot tell which is theirs. | `bots-desktop-fa-light.png`, `more-phone-fa-light.png` | `consistency`, `content-priority` |
| 2 | Operator area is reached only through «بیشتر» on phone, a sixth tab nobody expects; on desktop it is just a second group of the same list. No visual separation of "my stuff" vs "platform operations". | `more-phone-fa-light.png` | `navigation` (overloaded nav), `visual-hierarchy` |
| 3 | The sidebar's bottom block stacks the id code, the «ادمین» badge, «خروج», then the language select and the theme icon on one row with the icon far from the select. It reads as clutter, not as an account menu. | `bots-desktop-fa-light.png` | `visual-hierarchy`, `whitespace-balance` |
| 4 | Phone top bar shows brand + language select + theme button; the account (id, logout) is hidden under «بیشتر». The language `<select>` is a native box with a heavy border: the loudest element on every phone screen. | `bots-phone-fa-light.png` | `visual-hierarchy`, `system-controls` |
| 5 | Phone tab bar: «ربات جدید» is a primary action sitting in navigation as a peer of destinations; «کیف پول» and «بیشتر» are fine. «خریدها» and «تبلیغات» are two taps away. Active state is only a faint tint; labels are 11.5px. | `bots-phone-fa-light.png` | `touch-target-size`, `readable-font-size`, `primary-action` |
| 6 | Desktop: page header puts the primary button («ربات جدید») at the far **left edge** of a 1116px row while the title is at the right; the eye has to cross the whole page. Empty space between them on every page. | `bots-desktop-fa-light.png` | `visual-hierarchy`, `line-length-control` |
| 7 | Content column is `max-width:1180px` but pages that use cards (bots, servers) fill only the first third of it, so the right-hand 2/3 (left in RTL) is blank; pages that use tables stretch to full width. Inconsistent width. | `bots-desktop-fa-light.png`, `admin-servers-desktop-fa-dark.png` | `container-width` |
| 8 | No skip link, no `<h1>`-bound landmark: `<main>` has no id, the sidebar `<nav>` has no `aria-label`, `aria-current` is not set on the active link. Active link is set by class only. | `App.tsx` Shell | `skip-links`, `aria-labels`, `keyboard-nav` |
| 9 | Login on **desktop has no language/theme switch**: the `.topbar` is `display:none` ≥960px and Login reuses it. | `login-desktop-fa-light.png` | `consistent-help`, `accessible-authentication` |
| 10 | Loading = a card of grey bars for every page (same height whatever the page); after load the layout jumps. Error = a red notice with a raw server string («nobody is serving svc.v1.ads.stats»). | `advertise-phone-fa-light.png`, `admin-ads-pricing-desktop-fa-light.png` | `progressive-loading`, `content-jumping`, `error-feedback` |
| 11 | A notice placed directly in a `.grid` becomes a narrow grid cell: text overflows its own box (page-level error inside the Bot page). | `bot-desktop-fa-dark.png` | `horizontal-scroll`, `container-width` |
| 12 | Hash-route changes keep the old scroll position and do not move focus or set `document.title`; screen-reader and keyboard users get no page change signal. | `useRoute` in `lib.tsx` | `focus-states`, `voiceover-sr`, `heading-hierarchy` |
| 13 | Toasts sit above the tab bar with a hard-coded `calc(var(--tabbar)+82px)`, can cover the sticky action bar, errors vanish after 6 s with no way to re-read. | `ui.tsx`, `styles.css` | `toast-notifications`, `fixed-element-offset`, `z-index-management` |
| 14 | Nav labels use 12px uppercase tracking (`.nav-label`) — meaningless for Persian (no case) and below the 14px floor. | `bots-desktop-fa-light.png` | `font-scale`, `letter-spacing` |

## 2. Redesign

### 2.1 Layout skeleton
- **Desktop ≥ 960px:** fixed sidebar 248px (inline-start side; right in RTL) + content. Content wrapper `max-width: 1120px` (`container-width`), left-aligned to the sidebar edge, **not centred**, with `padding-inline: 32px`. Cards that do not need the full width (bots, servers) use a responsive grid that fills the row with at least two columns, or are listed as rows (see bots.md).
- **Phone < 960px:** sticky top bar (56px) + bottom tab bar (64px + safe area). Content `padding: 16px`, bottom padding = tab bar + 24px (`fixed-element-offset`).
- Breakpoints: 390 (design base), 600, 960, 1440 (`breakpoint-consistency`). One `960px` switch for shell, `600px` for field grids.
- z-index scale tokens: `--z-sticky 20`, `--z-tabbar 30`, `--z-dialog 40`, `--z-toast 50` (`z-index-management`).

### 2.2 Sidebar (desktop)
Top to bottom:
1. **Brand row**: mark + «پلتفرم ربات». One link to `#/`.
2. **«کنسول» group** (customer): ربات‌های من · ربات جدید (as a normal item, no colour) · کیف پول · خریدها · تبلیغ کردن. Names are verbs/nouns that differ from the operator group.
3. **«مدیریت پلتفرم» group** — only for operators: separated by a hairline and a one-line caption. Items get **operator-specific names**: نمای کلی · ربات‌های کاربران (was «نمونه‌ها») · خریدهای کاربران · سرورها · درخواست‌های شارژ (was «شارژها») · مدیریت تبلیغات (was «تبلیغات»). Operator group uses a different icon tint (`--ink-3`, not accent) so the two areas never look alike.
4. **Account block** (pinned bottom, one row): avatar-initial circle + Telegram name/id (Mono) + a «⋯» button opening a small menu (not a native select): زبان (فارسی / English), پوسته (روشن / تیره / خودکار), خروج. «خروج» is last and uses the danger token. This replaces three loose controls.
- Active item: 3px inline-start bar + `--accent-soft` fill + `aria-current="page"`. Item height 44px, icon 20px, label 15px. `.nav-label` becomes 13px, weight 600, no uppercase/tracking.

### 2.3 Top bar (phone)
Brand (left in LTR / right in RTL) · page title is NOT here (the page has its own h1). Inline-end: a single 44px **account button** (initial circle) opening the same account menu as 2.2 (language, theme, logout, and for operators a «مدیریت پلتفرم» entry). The native language `<select>` and the lone theme button disappear from the bar. This also fixes the operator entry point (audit #2).

### 2.4 Tab bar (phone)
Four destinations, all customer: **ربات‌های من · کیف پول · خریدها · بیشتر**.
- «ربات جدید» is no longer a tab; it is the primary button in the header of «ربات‌های من» and a round **+** action inside the empty state. (`primary-action`: nav items are destinations, not actions.)
- «بیشتر» = «تبلیغ کردن», «مدیریت پلتفرم» (operators only, as a labelled group), «تنظیمات حساب» (language/theme/logout). See more.md.
- Tab: icon 24px + label 12px/600 (12 is allowed for nav labels only), min 56×48 hit area, active = accent colour + 2px top indicator + icon fill, not just a tint. `aria-current="page"`. Badge slot for operators: pending top-ups count on «بیشتر» (announced with `contextual-live-badge-updates`).

### 2.5 Page header (shared `PageHeader`)
Structure: optional breadcrumb (only on 2nd-level pages) → `h1` (24/700 desktop, 22 phone) → one-line lead (≤ 70ch, 15px, `--ink-2`) → **primary action on the inline-end of the title row on desktop, full-width under the lead on phone** (one per page).
- Desktop: title+lead block `flex:1`, action `align-self:flex-start` — the action sits next to the text block, never pinned to the far edge of an empty row; the row is limited by the 1120 container so the distance is bounded.
- Breadcrumb on phone is collapsed to a single back link «‹ ربات‌های من» (44px target); full trail on desktop.
- Every route sets `document.title = "<h1> · پلتفرم ربات"` and moves focus to the `h1` (`tabIndex=-1`) on route change; scroll resets to top (`voiceover-sr`).

### 2.6 Global patterns
- **Skip link**: first focusable element «رفتن به محتوا», visible on focus, targets `<main id="main" tabIndex={-1}>`.
- **Loading**: per-page skeleton that mimics the page's real structure (header + N rows/tiles), `aria-busy` on `<main>`, shown only after 150ms to avoid flash; heights reserved to avoid layout jump (`progressive-loading`, `content-jumping`).
- **Error**: `ErrorState` (icon, human sentence from an error-code map, «تلاش دوباره» button). Never print a server string; unknown codes show «مشکلی پیش آمد. دوباره تلاش کنید.» with the raw code in a collapsed «جزئیات فنی» disclosure (Mono). Page-level errors span the full content width (never a bare grid child).
- **Empty**: icon + 1 sentence (why) + 1 action; see components.md `EmptyState`.
- **Toast**: bottom-centre on phone above tab bar via CSS var `--toast-offset`, bottom-inline-end on desktop; ok 4s, error stays until dismissed (×) or 10s; `role=status` for ok, `role=alert` for error.
- **Offline / session expired**: a slim top banner «ارتباط قطع است» / redirect to login with a `next` param (already present) and a toast «دوباره وارد شوید».
- Motion: 120–200ms, transform/opacity only; none under `prefers-reduced-motion`.
- Operator reach: operators see «مدیریت پلتفرم» in the sidebar (desktop) and in the account menu + «بیشتر» (phone). A non-operator hitting `#/admin*` sees a 404-style «این صفحه برای شما نیست» with a link home (today it silently shows Bots, which looks like a bug).

## 3. Acceptance (screenshot review)
390×844 and 1440×900, fa and en, light and dark, for: normal customer, operator, loading, error, empty, 404/forbidden.
- Customer and operator groups are unmistakably different; no two nav items share a label.
- Phone: 4 tabs, no horizontal scroll, account menu reachable in one tap from every page, tab bar never covers the last row (scroll to bottom).
- Desktop: header action is within ~300px of the title; content width the same on every page.
- Keyboard: Tab → skip link first → account menu → nav; focus ring visible and never hidden by sticky bars (`focus-not-obscured`).
- Route change: title changes, focus on h1.
- Login desktop has language/theme switches.
