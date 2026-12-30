# Shared components and tokens — overrides

> **Scope:** `ui.tsx`, `lib.tsx`, `pages/common.tsx`, token/base/component sections of `styles.css`.
> Skill queries used: `data table mobile`, `empty state`, `form validation`, `skeleton loading`, `toast notification`, `stepper wizard progress` (all on-topic). `dark mode`, `theme toggle`, `rtl` returned no match: those parts are general guidance.

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | **Contrast fails** (measured): `--muted #6b7280` on `--bg #f4f5f7` = 4.43:1; danger text `#dc2626` on `--danger-soft #fee2e2` = 3.95:1; ok text on ok-soft 4.57 and warn on warn-soft 4.51 are borderline. Muted text is used for dates, leads and hints everywhere. | `bots-phone-fa-light.png`, `wallet-phone-fa-light.png` | `color-contrast`, `color-accessible-pairs` |
| 2 | Input and switch borders `#d1d5db` on white = **1.47:1**; fields are almost invisible on desktop. | `wallet-desktop-fa-light.png` | `color-accessible-pairs` (3:1 for UI components) |
| 3 | Base text is 15px with 13–13.5px for secondary/leads and 12px for pills, hints, tile notes; on phone the min input font is 15px (iOS zoom on focus < 16px). | `wallet-phone-fa-light.png` | `readable-font-size`, `font-scale` |
| 4 | Buttons: one global `button{}` style paints **every** button primary blue (incl. «مدیریت» next to «جزئیات», «ربات جدید» in header and tab bar). Variants are classes (`secondary`, `ghost`, `danger`), `.btn` is an `<a>` shim. Min-height 40 (34 for ghost, 38 for icon): below 44. Disabled = opacity .5 with no explanation. | `bots-phone-fa-light.png`, `wallet-phone-fa-light.png` (washed-out «ارسال درخواست») | `primary-action`, `touch-target-size`, `state-clarity` |
| 5 | Focus ring defined once at the bottom of the file under a *domain* comment, applies only to `a, button, input, [tabindex]` — not `select`, `textarea`, `summary`, `dialog`. | `styles.css` | `focus-states` |
| 6 | Cards: every container is a bordered, shadowed card; `.card + .card` margin hack misaligns grid siblings (wallet history card sits 16px lower than the form). Tiles + cards + list rows each use different radius/padding/shadow. | `wallet-desktop-fa-light.png` | `elevation-consistent`, `visual-hierarchy`, `spacing-scale` |
| 7 | StatTile: value text 28px weight 600 for plain strings like the plan name «Uploader dev» (wraps to two lines at 390) and for money, so a tile's height depends on content; «TON ۴» wraps unit first in fa. | `bot-phone-fa-light.png`, `wallet-phone-fa-light.png` | `number-tabular`, `visual-hierarchy` |
| 8 | Money: `money()` returns `"۴ TON"` as one string; in an RTL run the unit lands on the wrong side («TON ۴»), and trailing precision is inconsistent (`۴` vs `4.00`). Persian digits are used for amounts but placeholders (`2.5`, `10`, `123456789:AA…`) stay Latin. | `wallet-phone-fa-light.png`, `purchases-phone-fa-light.png` | `number-tabular`, `long-token-wrapping` |
| 9 | Dates: `when()` always prints date **and** time («۹ آبان ۱۴۰۵، ۱۲:۰۴») — noise for expiry and history; no relative form («۳ روز دیگر»). | `bots-phone-fa-light.png` | `content-priority` |
| 10 | Pills/badges: `.pill` (3 colour classes + `off`/`bad` duplicates), `.badge`, `.dchip` (domain-only) — three chip systems; sizes 11–14px. | `bot-phone-fa-light.png` | `compact-label-overflow`, `consistency` |
| 11 | Notice: error/ok/warn share one box; warn in dark is olive on olive with `currentColor` border. No dismiss, no action slot; `.notice{margin-bottom:16px}` leaks spacing. | `bot-phone-fa-dark.png` | `color-dark-mode`, `error-recovery` |
| 12 | Confirm/Prompt: native `<dialog>` (good), but the heading is 15px, body `.muted.small` (13px grey), no icon for danger, no busy state on the confirm button, Prompt is reused for numeric input (settings, category id) with no validation message. | `ui.tsx` | `form-labels`, `loading-buttons`, `error-feedback` |
| 13 | Tables: `white-space:nowrap` on every cell → at 1116px the instances table overflows and its action column is **clipped** with no visible scroll affordance; sticky `th` inside `overflow-x:auto` does not stick. Phone gets a separate hand-built list (two implementations to maintain). | `admin-instances-desktop-fa-light.png` | `horizontal-scroll`, `data table mobile` (card layout) |
| 14 | Skeleton is one generic card of 3 bar widths; Empty is a centred card with a faded 36px icon and no action unless the page adds one. | `advertise-phone-fa-light.png` | `empty-states`, `progressive-loading` |
| 15 | No copy-to-clipboard component outside the domain section (ids, order refs, tokens use `<code>` or plain text). | `bot-phone-fa-light.png` (instance id) | `long-token-wrapping`, `aria-labels` |
| 16 | `<select class="lang">` for language; the `Switch` is a real switch but its off colour fails 3:1. | `bots-phone-fa-light.png` | `system-controls`, `color-accessible-pairs` |

## 2. Redesign

### 2.1 Tokens (both themes defined together — `dark-mode-pairing`)
Keep the existing semantic names (`--bg --surface --surface-2 --line --text …`) but retune and add. Raw hex only inside `:root`; components use tokens (`color-semantic`).

| Token | Light | Dark | Note |
|---|---|---|---|
| `--bg` | `#F6F7F9` | `#0F1216` | page |
| `--surface` | `#FFFFFF` | `#171B21` | cards, sidebar |
| `--surface-2` | `#F1F3F6` | `#1E232B` | inset, zebra, code |
| `--line` | `#E3E6EB` | `#2A3039` | hairlines (decorative) |
| `--line-strong` (control borders) | `#7B8594` (3.7:1 on white) | `#6B7482` (≥3:1 on `--surface`) | inputs, switch off, checkboxes |
| `--text` | `#111827` | `#E7EAEE` | |
| `--text-2` | `#374151` | `#C3C9D2` | leads, secondary |
| `--muted` | `#566070` (5.8:1 on `--bg`) | `#9AA3AF` | hints, timestamps |
| `--accent` | `#1D4ED8` (6.7:1 on white) | `#7DB0FF` | links, focus, active nav |
| `--accent-solid` / `--on-accent` | `#2563EB` / `#FFFFFF` (5.2:1) | `#5B9BFF` / `#0B1220` | primary button fill |
| `--accent-soft` | `#E9EFFD` | `rgba(125,176,255,.16)` | active nav, info chip |
| `--ok` text / soft | `#166534` / `#DCFCE7` (6.5:1) | `#6EE7A0` / `rgba(110,231,160,.14)` | |
| `--warn` text / soft | `#92400E` / `#FEF3C7` (6.4:1) | `#FBBF24` / `rgba(251,191,36,.14)` | |
| `--danger` text / soft | `#B91C1C` / `#FEE2E2` (5.3:1) | `#FCA5A5` / `rgba(252,165,165,.14)` | |
| `--danger-solid` / `--on-danger` | `#DC2626` / `#FFFFFF` | `#EF4444` / `#FFFFFF` | filled destructive only |
| `--ring` | `#1D4ED8` | `#7DB0FF` | 2px, 2px offset |
Verify every text/background pair with a contrast tool in the acceptance pass; the numbers above were computed for the light set.

Scale tokens:
- **Spacing** 4/8/12/16/24/32/48 (`--sp-1…--sp-7`); card padding 16 phone / 24 desktop; section gap 24.
- **Radius** 8 (controls), 12 (cards), 999 (chips). **Elevation**: `--shadow-0` none (default cards use a 1px border only), `--shadow-1` `0 1px 2px rgba(16,24,40,.06)` (raised surfaces: sticky bars), `--shadow-2` `0 8px 24px rgba(16,24,40,.16)` (dialog, menu, toast). No other shadows. Dark: borders carry elevation, shadows 40% stronger.
- **Type** (Vazirmatn): 12 (nav labels, timestamps only) · 14 (secondary, table cells, hints) · 16 (body, inputs — never below 16 on phone) · 18 (card titles) · 22/24 (h1) · 28 (stat values, tabular). Weights 400/500/600/700; line-height 1.7 body (Persian), 1.35 headings. Mono = JetBrains Mono for ids, tokens, order refs, DNS (MASTER deviation).
- **Focus**: `:where(a,button,input,select,textarea,summary,[tabindex]):focus-visible{outline:2px solid var(--ring);outline-offset:2px}` in the base layer; never removed.
- **Motion**: `--t-fast 120ms`, `--t-base 200ms`, ease-out; all gated by `prefers-reduced-motion`.

### 2.2 Components (what to keep / change / add)

**Button** — *change*. A `<Button variant size>` and `<LinkButton>` (renders `<a>`), replacing the global `button{}` rule. Variants: `primary` (solid accent; **max one per screen section**), `secondary` (surface + 1px `--line-strong`), `ghost` (text only, for inline tools), `danger` (text in `--danger`; `danger-solid` only inside a confirm dialog). Sizes: `md` 44px (default, phone and desktop), `sm` 36px **only** inside dense desktop tables (with 8px gaps; web-target-size ≥ 24 satisfied). Icon-only needs `aria-label` + tooltip. States: hover (+4% tint, not `filter`), pressed (scale .98, 80ms), `loading` (spinner replaces icon, label stays, `aria-busy`, disabled), disabled (opacity .55 **and** a `title`/hint saying why when it is a primary action). Cursor pointer.

**Card / Surface** — *change*. `<Card>` (border 1px `--line`, radius 12, no shadow, padding 16/24) with optional `<Card.Header title lead action>`; remove `.card + .card` margin and use `gap` on the parent stack (fixes wallet misalignment). `Section` = un-boxed heading + content for inside cards (structure by space, per bot-domains spec). Rule: no card inside a card.

**StatTile → `Stat`** — *change*. Label 14 muted, value 28 tabular, note 14 muted. Values that are text (plan name) use 18/600, not 28. Optional `href` (whole tile is a link, with arrow) so overview tiles lead somewhere. Grid: `repeat(auto-fit,minmax(160px,1fr))`.

**Chip / Status** — *change + merge*. One `<Chip tone icon>` with tones `neutral|info|ok|warn|danger`, always icon + text (`color-not-only`), 14px, height 28, radius 999, tinted background + dark text from the token table. Merge `.pill`, `.badge`, `.dchip`. Chip collections wrap, never truncate (`chip-collection-reflow`).

**Field / Input** — *change*. `<Field label hint error>`: visible label 14/500 above, input 44px min height, **16px font**, border `--line-strong`, radius 8; hint under (14 muted); `error` replaces hint with icon + message in `--danger`, `aria-invalid`, `aria-describedby`, error shown on blur/submit not on first keystroke. Required marked with text «(اجباری)», optional with «(اختیاری)» (not asterisks). `inputMode`, `autocomplete`, `dir="ltr"` for numeric/technical inputs, with **Persian digits accepted** (already in `toMinor`). `<Select>` stays native with the same border/height and a custom chevron. `Switch` off-state uses `--line-strong`, knob has a 1px border; whole row is the 44px target.

**Notice / Banner** — *change*. `<Notice tone title action onDismiss>`: left stripe 3px + tint + icon, title optional, body 15px, optional action button («تلاش دوباره»). Error uses `role=alert`, others `role=status`. No outer margin (the parent stack spaces it). Dark: tinted bg + `--*` text colours from the table (no olive-on-olive).

**Dialog (Confirm/Prompt)** — *keep native `<dialog>`, change*: title 18/600; destructive dialogs show the consequence line first («کارزار همین الان تمام می‌شود و ۱٫۵ TON به کیف پول شما برمی‌گردد»); confirm button names the action («پایان کارزار», not «تأیید»); confirm shows loading; focus starts on the safe button for destructive, on the input for Prompt; Prompt gets `type`, `inputMode`, validation message, and a typed-confirmation variant for irreversible deletes. Phone: centred card with 16px margin (not a bottom sheet in this panel, keep current), max-width 480.

**DataTable / ResponsiveList** — *add, replaces `table`+`.list` duplicates*. One component takes `columns` and renders:
- ≥ 960px: real `<table>`, cells wrap (no global nowrap; only ids/dates `nowrap`), sticky header inside a `max-height` scroller **or** page-level (not both), row actions in a trailing column with a `⋯` menu when > 2 actions, sticky inline-end action column, zebra off, row hover.
- < 960px: each row becomes a 2-line card row: line 1 = primary text + status chip, line 2 = up to 3 meta values separated by dots, trailing chevron or one main action; secondary actions behind `⋯`. No horizontal scroll.
Use for: purchases, admin purchases, admin instances, topups, ads campaigns, settlements.

**EmptyState** — *change*. Not a card by default: centred icon (24px, `--muted`) in a 48px soft circle, title 18/600, one sentence (why/what next, ≤ 60ch), **one** primary action (or a secondary link when no action exists). Variants: `first-use` (action), `no-results` (clear filters), `forbidden`.

**Skeleton** — *change*: `Skeleton.List|Tiles|Form|Page` mimicking real shapes; shimmer disabled under reduced motion; 150ms delay.

**ErrorState** — *add* (see shell.md): human sentence from an error-code map in `i18n`, retry, collapsed technical detail.

**CopyField / CopyButton** — *add, generalise from the domain section's `cf`*: used for instance id, order reference, token hints, URLs. Icon button inside the field at inline-end, accessible name, check icon 1.5s + polite live region «کپی شد».

**Toast** — *change*: described in shell.md; one at a time visible on phone (stack on desktop), includes optional «برگشت»/«مشاهده» action.

**PageHeader, AccountMenu, TabBar, Sidebar** — *add/change*: see shell.md.

**Tabs (sub-navigation)** — *add*: an underline `Tabs` component (role=tablist semantics for in-page, or nav links for routed) used by the ads admin area; replaces the row of blue/white `btn`s which look like primary buttons. Horizontally scrollable on phone with a visible fade at the edge.

### 2.3 Formatting helpers (`lib.tsx`)
- `money(amount, asset)` → returns a JSX-safe pair: amount in tabular figures (`<bdi dir="ltr">` isolating a Latin-digit-or-Persian-digit number) + unit in a muted smaller span after the number: «۴ TON» reading naturally in fa (number first, unit second). Fixed rule: show **at most 4 decimals, trim zeros**, minimum 0 decimals; `<abbr>` not needed. Provide `moneyPlain()` for `aria-label`s.
- Digits: fa shows Persian digits in prose and amounts; **technical values** (ids, tokens, domains, chat ids, order refs, versions «1.0.0») always Latin in Mono + `dir=ltr`. Placeholders follow the same rule («مثلاً ۲٫۵» for amounts).
- Dates: `when()` gains styles: `date` («۹ آذر ۱۴۰۵»), `datetime`, `relative` («۳ روز دیگر», «دیروز»; Intl.RelativeTimeFormat `fa`). Expiry uses relative with the absolute date in `title`. Jalali calendar is already used by `fa-IR`, keep.
- Numbers: `n()` stays; large counters use grouping.
- Plural/ICU: avoid «۱ ربات(ها)»; use proper singular/plural strings.

### 2.4 Copy conventions (Persian)
Verbs, not nouns, on buttons: «افزودن», «تمدید», «ارسال درخواست». Avoid «پلن» where «طرح» is natural (decide once: use «طرح»), «نمونه» → «ربات», «کمپین» → «کارزار تبلیغاتی» or «تبلیغ», «اپراتور» is fine for staff. Errors: say what happened + what to do. Sentence case, no trailing periods on titles, a period on sentences.

## 3. Acceptance
Build a one-page `#/__kit` (dev only) showing every component in every state, shot at 390 and 1440 in fa/en × light/dark: button variants × (rest/hover/focus/loading/disabled), fields (rest/focus/error/disabled), chips × 5 tones, notices × 4, empty/skeleton/error, table↔card at both sizes, dialog destructive + prompt, copy field, toast. Pass criteria: every text pair ≥ 4.5:1 and every control border ≥ 3:1 (checked with a script over computed styles), all targets ≥ 44px on phone, focus ring visible on all, no horizontal scroll at 390, RTL mirrored icons correct.
