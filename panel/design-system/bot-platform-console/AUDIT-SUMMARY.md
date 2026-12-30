# Panel audit summary (customer + operator console)

> Audit date 2026-10-31 · method: ui-ux-pro-max skill rules + 78 screenshots of the live dev stack (390×844 and 1440×900, fa light/dark for every route, en light for bots / wallet / admin-instances) + code review. Screenshots: `/tmp/claude-1000/-home-javad-Desktop-my-projct-git-home-claude-CreatorBotV3/e5e44852-dc9d-4c34-babc-4213b87730a2/scratchpad/audit/`.
> Per-page specs: `pages/shell.md`, `pages/components.md`, `pages/{bots,bot,new-bot,wallet,purchases,earnings,advertise,more,login,admin-overview,admin-instances,admin-purchases,admin-servers,admin-topups,admin-ads}.md`. The domain section keeps `pages/bot-domains.md`.

## Top 15 problems, ranked by impact

1. **No visual hierarchy / one weight for everything.** Every container is the same bordered card, every button is the same blue, every number is 28px bold. Users cannot tell the primary action, the key fact (time left, balance, pending top-ups) or the status. (`visual-hierarchy`, `primary-action`; all pages.)
2. **A single global `button{}` style makes every button primary** (two blue buttons per bot card, «ربات جدید» twice on phone, ghost «تأیید» for approving money). Needs a Button component with variants and one primary per section. (`components.md` #4.)
3. **Contrast and control borders fail WCAG**: muted text on page bg 4.43:1, danger text on danger-soft 3.95:1, input/switch borders 1.47:1 (measured). Fields disappear on desktop. (`color-contrast`, `color-accessible-pairs`; `components.md` #1–2.)
4. **Raw server errors in English** («nobody is serving svc.v1.ads.stats») as the entire page, or as a narrow overflowing box (Bot page, Advertise, all five ads admin routes). Optional services (ads) make the whole page look broken. (`error-feedback`, `error-recovery`.)
5. **Operator table is clipped**: admin instances' action column (set buttons / category) is cut off at 1440 with no scroll cue; settlements/purchases share the pattern. Two parallel implementations (table + list) per page. (`horizontal-scroll`, `data table mobile`.)
6. **Navigation: duplicated labels and an unexpected operator entry.** «خریدها»/«تبلیغات» exist in both customer and operator groups; on phone the operator area is hidden under «بیشتر» (a junk drawer with five unlabeled controls); «ربات جدید» (an action) occupies a tab. (`shell.md` #1–5, `more.md`.)
7. **Money and numbers are mis-set in RTL**: unit lands before the number («TON ۴»), amounts duplicate their asset («TON TON ۴»), Latin placeholders in Persian, dates always with clock time, no relative time («۳۰ روز دیگر»). (`number-tabular`, `content-priority`; `components.md` #7–9.)
8. **Forms/panels open below their list** (ads sponsor/category edit, advertise form after rows), off-screen on phone; submit errors are 6-second toasts instead of field errors; Prompt dialogs are used for numeric input and ids with no validation. (`primary-action`, `form-labels`, `error-feedback`.)
9. **Bot page is seven equal boxes** that repeat information (status/plan/version tiles + banner + subscription), hide the expiry in grey text, show jargon («دکمه‌های پلتفرم») and a raw `inst:pur_…` id; error from one section lands as a stray box at the bottom. (`bot.md`.)
10. **Wallet doesn't tell the user how to pay** (card number / wallet address / amount to send are absent), duplicates balance tiles, and the primary button is a washed-out disabled button with no reason. (`wallet.md`.)
11. **Desktop layout is unbalanced**: header actions stranded at the far edge, one card filling a third of the row, wallet columns misaligned by the `.card + .card` margin hack, inconsistent content width between card pages and table pages. (`container-width`, `spacing-scale`; `shell.md` #6–7.)
12. **Type is too small and inconsistent**: 15px base, 12–13.5px for hints/leads/pills, 11.5px tab labels, 12px uppercase nav caps (meaningless in Persian); inputs 15px (iOS zoom). No type scale tokens. (`readable-font-size`, `font-scale`.)
13. **Wizard (new bot)**: wrapping dot-stepper without "step X of N", plan choice crammed into one button with five pills, token step without BotFather guidance or inline validation, form state lost when going to top up. (`new-bot.md`.)
14. **Login has no fallback when the Telegram widget doesn't load** (blank gap, no message — common behind filtering), no language/theme switch on desktop, no value statement. (`login.md`.)
15. **Accessibility gaps**: no skip link, no `aria-current`, no focus move/title on route change, focus ring only on a subset of elements, icon-only buttons with `title` only, status relying on colour (domain-only chips are the one good pattern). (`shell.md` #8, #12; `components.md` #5.)

## Proposed build order

### Phase 0 — Foundation (one agent, blocks everything)
Files: `styles.css` split + `tokens.css`, `ui.tsx`, `lib.tsx`, `pages/common.tsx`, `App.tsx`, `i18n.tsx` (error-code map).
1. `styles/tokens.css` (both themes, scale, z-index, motion) + `styles/base.css` (reset, focus ring, type) + `styles/components.css` (Button, Card, Chip, Field, Notice, Dialog, Toast, Skeleton, EmptyState, ErrorState, DataTable/ResponsiveList, CopyField, Tabs, PageHeader, Stat).
2. Components in `ui.tsx` (or `ui/*.tsx`): Button/LinkButton, Card, Chip, Field/Select/Switch, Notice, Dialog (Confirm/Prompt), Toast, Skeleton.*, EmptyState, ErrorState, ResponsiveList, CopyField, Tabs, PageHeader, Stat.
3. `lib.tsx`: `money()` (JSX, number-first), digit policy, `when()` styles + relative; `useRoute` focus/title hook.
4. Shell (`shell.md`): sidebar groups with distinct operator names, account menu, 4-tab bar, skip link, top bar, 404 for non-operators.
5. `#/__kit` dev page for the screenshot matrix (acceptance in `components.md`).
Gate: kit screenshots reviewed at both sizes/themes; contrast script passes. Keep old class names working during migration (alias) so page work can start per page.

### Phase 1 — Pages, two parallel lanes (after Phase 0 merges)
Each page owns a CSS file `styles/pages/<page>.css` (imported by its page file) so lanes never touch the same stylesheet; shared `common.tsx` is frozen after Phase 0.
- **Lane A — customer console** (files: `Bots.tsx`, `Bot.tsx`, `Earnings.tsx`, `NewBot.tsx`, `Wallet.tsx`, `Purchases.tsx`, `Advertise.tsx`, `More.tsx`, login in `App.tsx`→ move to `pages/Login.tsx`, CSS: `styles/pages/{bots,bot,new-bot,wallet,purchases,advertise,more,login}.css`). Order: bots → bot (+earnings) → wallet → new-bot → purchases → advertise → more → login. (`Domains.tsx` is untouched by this lane; it is being redone separately.)
- **Lane B — operator console** (files: `Admin.tsx` split into `admin/{Overview,Instances,Purchases,Servers,Topups}.tsx`, `AdminAds.tsx` split into `admin/ads/{Overview,Sponsors,Categories,Pricing,Payouts}.tsx`, CSS: `styles/pages/admin-*.css`). Order: topups → instances → overview → purchases → servers → ads (all five routes together, since they share `Tabs`).
Shared dependency: `PurchaseList` is used by customer purchases and admin purchases — Lane A builds it as the shared `ResponsiveList` consumer in `components/PurchaseList.tsx` **in Phase 0** to avoid a collision, Lane B only passes `showUser`.

### Phase 2 — QA pass
Full screenshot matrix (fa/en × light/dark × 390/1440) for every page; contrast and target-size scripts; keyboard walk-through; copy review by a native Persian speaker; remove old CSS (`.pill`, `.badge`, `.dchip`, `.lock`, `.card + .card`, global `button`).

### Needs owner / backend decisions before building
- Wallet pay instructions (card number / crypto address) need to come from config/API; today none are exposed.
- «ورود از طریق ربات» fallback for login needs a one-time-link flow.
- Admin instances/purchases filters, paging and `?health=` links need server-side query params (or client-side filtering of the first 100).
- Server heartbeat «قطع» threshold and drain/resume actions.
- Cancel/stop-auto-renew entry on the Bot page (none exists today).
- Terminology to fix once: «طرح» vs «پلن», «ربات» vs «نمونه», «کارزار» vs «کمپین», «اسپانسر».

## Capture gaps
- **Ads service down in the dev stack** → every ads screen (Advertise, five admin ads routes, Earnings card, admin-instances category action visibility) captured in error state only; loaded states are audited from code.
- **No top-up requests / single product catalogue** in dev data → admin topups captured empty; new-bot only step 1 (plan, token, result steps audited from code).
- **Only 1–2 rows** in purchases/instances/servers → paging, long-list, mixed-state rows not seen.
- Telegram login widget did not load in headless Chrome (offline `telegram.org`) → login captured in its widget-failed state (documented as a finding).
- No full-page shots below the sticky bars were hidden/injected: pages were captured by resizing the viewport to full height, so sticky top bar and bottom tab bar appear once each in position. The webprobe account (public address) bot page was not captured (domain section out of scope).
- Dark-mode, RTL and theme-toggle guidance had no match in the skill database (0 results); marked as general guidance.

## Owner decisions (2026-10-31) — binding for the build

1. **Wallet top-up:** show the platform's **TON wallet address** (config `TON_DEPOSIT_ADDRESS` in paneld) with a copy field and QR-free text, plus the **comment/memo the user must put on the transfer**: a code tied to their top-up request (e.g. `TP-<topup id>`), so the operator can match the payment. Flow: user enters the amount → a top-up request is created → the screen shows address + exact amount + memo, each copyable, and what happens next (operator confirms; status visible in the list).
2. **Login fallback:** yes — the user can get a **one-time login link from the hub bot** (`/start login` or a «ورود به پنل» button). Short-lived, single-use.
3. **Terminology (use everywhere, fa):** «پلن» (not طرح), «ربات» (not نمونه — including the operator's instances list), «کمپین» (not کارزار).
4. **Operator lists:** search and paging — `creatorv1.Page` now has `Query` and `Status`; `TopupsRequest` has `Limit`/`Offset`/`Query` (creator implements them).
5. **Cancel automatic renewal:** yes — new subjects `svc.v1.creator.renewal.cancel` / `.resume` (`RenewalRequest{Caller, User, Instance}` → `Instance`). Bot page shows the state and the action; cancelling keeps the bot running to the end of the paid term.
