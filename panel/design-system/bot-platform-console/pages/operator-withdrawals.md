# Operator «برداشت‌ها» (`#/admin/withdrawals`) — audit + spec

> Written before the code (2026-11-06). Follows MASTER.md and reuses the primitives of `admin-topups.md` (Tabs, StatusChip, Notice, Dialog, Field, CopyButton, FilterChips, `useLive`, `useHashQuery`). Backend: `wallet/WITHDRAW.md`, `platform-contracts/wallet/v1/wallet.go`.
> ui-ux-pro-max searches run (`--domain ux`: "confirm irreversible financial action", "copy button monospace crypto address", "error summary validation") returned only generic confirmation/feedback rules and the focusable-error-summary rule; nothing specific to payout flows. The flow design below is therefore **labelled project reasoning**, grounded in WITHDRAW.md (state machine, "why processing"), not a verified skill match.

## 1. Audit (what exists, what is missing)

| # | Finding | Evidence | Rule |
|---|---|---|---|
| 1 | There is no withdrawals page, route, nav entry or dashboard count at all. The wallet has the queue (`admin.withdrawals`) but the operator cannot reach it. | `App.tsx`, `Shell.tsx`, `Overview.tsx` | `empty-nav-state`, `content-priority` |
| 2 | The closest model, Top-ups, has **one step**: «تأیید» / «رد». Withdrawals have **three** and order matters: claim -> send TON by hand -> record hash. Copying Top-ups' two buttons would let an operator send money while the row is still `pending`, and the user could then cancel and be paid twice (WITHDRAW.md "چرا processing"). | `Topups.tsx` vs WITHDRAW.md §3 | `confirmation-dialogs`, `destructive-emphasis` |
| 3 | Top-ups rows hold a copyable *reference* in a short, truncated form (`shortRef`). A payout needs the **whole** address and the **exact** amount to be copied; `amount()` in `lib.tsx` rounds to 4 decimals, which is wrong for a payment. | `lib.tsx amount()`, `Topups.tsx` | `number-tabular`, `long-token-wrapping` |
| 4 | Top-ups' reject dialog is a plain reason field. Rejecting a `processing` withdrawal after the TON was sent makes the platform pay twice, so the same dialog would be dangerous. | WITHDRAW.md table | `destructive-emphasis`, `confirmation-dialogs` |
| 5 | Top-ups gives the operator no user history; WITHDRAW.md names the real risk: card/manual top-ups mint balance that can then be withdrawn as TON. The operator's only check is the user's statement. | WITHDRAW.md §4, `svc.v1.wallet.statement` | `content-priority`, `progressive-disclosure` |
| 6 | Top-ups rows warn after 24 h with a tint only. A claimed payout stuck for hours is money in limbo and must be stated in words. | `row-warn` | `color-not-only` |
| 7 | Errors are toasts. `duplicate_tx_hash` / `bad_tx_hash` belong on the field; `already_decided` needs to say who decided and refresh. | `useFail` | `error-placement`, `error-recovery` |

## 2. Spec

### 2.1 Page
- Route `#/admin/withdrawals?status=<pending|processing|sent|rejected|cancelled>` (default `pending`), operator only (`Forbidden` for others, same as other `/admin` routes). Nav entry «برداشت‌ها» (icon ArrowUpFromLine... `Banknote`) in the platform list with a count of pending + processing, same `nav-count` pill as top-ups.
- Header: h1 «برداشت‌ها», lead «درخواست‌های برداشت TON. هر پرداخت سه قدم دارد، به همین ترتیب.» Under it one quiet line of three numbered steps: ۱ شروع پرداخت · ۲ ارسال TON از کیف خودتان · ۳ ثبت هش تراکنش.
- Tabs (counts): «در انتظار» · «در حال پرداخت» · «پرداخت‌شده» · «ردشده» · «لغوشده». Counts for the first three come from `admin.withdraw.totals`; rejected/cancelled are counted from one capped page (100) and shown «۱۰۰+» when there is more. Pending count uses `warn`, processing `info` badge; others plain.
- Cards, not a table: every row needs room for large copy fields. 1 column on a phone, 1 column max-width 880 px on desktop (a payout is done one at a time; two columns would invite sending the wrong amount).
- «نمایش بیشتر» loads the next cursor page and appends.

### 2.2 Card by status
Common head: `#id` · status chip (icon + text) · created «۲ ساعت پیش» · user Telegram id (Mono, copy) · «ریز حساب» disclosure.
Quiet risk line (pending + processing only, `muted small`): «واریز کارتی یا دستی موجودی می‌سازد؛ پیش از پرداخت مبلغ بالا سابقهٔ کاربر را ببینید.»

- **pending**: kv summary (amount requested · fee · **payout**) and the address in short form **without a copy button** (nothing here can be sent from). Actions: primary «شروع پرداخت», danger «رد». Row is `row-warn` after 24 h with the text «بیش از ۲۴ ساعت در صف».
- **processing**: a framed «برای پرداخت» block with three `PayField`s, each a large Mono LTR value with its own full-width copy button (>= 44 px): **آدرس** (wraps anywhere), **مبلغ دقیق برای ارسال** (`payout`, exact decimal, ASCII digits, unit after), **کامنت (memo)** — if empty: «بدون کامنت؛ چیزی ننویسید». Below: «شروع‌شده توسط <id> · <time>». Actions: primary «ثبت هش تراکنش», danger «رد». If `claimed_at` is older than 1 h: warn Notice «این پرداخت بیش از یک ساعت است باز مانده. اگر TON را فرستاده‌اید هش را ثبت کنید؛ اگر نه، رد کنید.»
- **sent**: payout, tx hash (short + copy), decided by/at. No actions.
- **rejected**: reason (shown to the user), decided by/at. **cancelled**: «لغو توسط کاربر». No actions.
- **Order is structural, not advisory**: «ثبت هش» is rendered only when `status === 'processing'`; a pending row has no such control at all, and the hub refuses `approve` on rows the wallet says are not claimed (`not_claimed`).

### 2.3 Dialogs
- **Claim** (Dialog, warn icon): title «شروع پرداخت #۱۲»; consequence in bold first: «از این لحظه کاربر نمی‌تواند درخواست را لغو کند. این کار را پیش از فرستادن TON انجام دهید، نه بعد از آن.»; summary (user, payout); buttons «انصراف» (initial focus) / «شروع پرداخت». Success: row moves to «در حال پرداخت» (tab switches to processing, the claimed row is on top) + toast.
- **Record hash**: shows payout and address (short) as a reminder; one required field «هش تراکنش» (Mono LTR, `autocomplete=off`, paste friendly, hint «۶۴ نویسهٔ هگز یا base64»); client check = wallet's `validTxHash` (1-128 chars of `A-Za-z0-9+/=-_`, no spaces); errors inline on the field (`role=alert`): empty, bad characters, server `bad_tx_hash`, `duplicate_tx_hash`. Button «ثبت و پایان پرداخت». Hint line: «با ثبت هش، پرداخت قطعی می‌شود و برگشت ندارد.»
- **Reject**: reason required (<= 500), presets as chips. For a **processing** row, a warn Notice at the top: «فقط اگر TON نفرستاده‌اید رد کنید. اگر فرستاده‌اید، رد کردن مبلغ را به کاربر برمی‌گرداند و او دوبار پول می‌گیرد؛ به‌جایش هش را ثبت کنید.» plus a required checkbox «تأیید می‌کنم که چیزی نفرستاده‌ام» gating the button. Button «رد درخواست».
- **Statement** (disclosure, lazy): last 10 lines `GET /api/admin/users/{id}/statement`: reason label · signed amount (+/-, colour AND sign) · date · balance after; «سابقهٔ بیشتر» not offered (10 is the check; the full statement is the wallet's). If the call is unavailable: quiet «ریز حساب در دسترس نیست».

### 2.4 Errors and concurrency
- `already_decided` -> page `Notice warn`: «این درخواست پیش‌تر تعیین‌تکلیف شده است.» + the wallet's message (names who) ; list reloads; dialog closes.
- `duplicate_tx_hash`, `bad_tx_hash` -> on the field, dialog stays open.
- `not_claimed` / `not_cancellable` / `withdrawal_not_found` -> generic mapped sentence + reload.
- Idempotency: keys are made **in the hub** from `withdrawal id + operator (session) + action` (`panel:wd:claim|approve|reject:<id>:<operator>`), never by the browser; a double click or retry after a timeout replays and does not conflict. `claimed_by` / `decided_by` = `user:<session id>`, never from the body.

### 2.5 Dashboard
«نمای کلی» -> «Needs action»: a card «برداشت در انتظار پرداخت» with `pending_count` (which already includes processing) linking to the pending tab; the sub-label adds «N در حال پرداخت» when some are claimed. Style = the existing `ov-act` warn card. Hidden when 0.

### 2.6 States, a11y
Loading skeleton cards; error with retry; refresh every 30 s without flashing (`useLive`); busy card disables its buttons. Empty: pending -> ok-tone «صف برداشت خالی است»; processing -> «پرداخت بازی نیست»; sent/rejected/cancelled -> «موردی نیست». Every status chip has icon + text. Copy buttons announce «کپی شد» politely and have names («کپی آدرس»…). Dialog focus: safe button first for claim/reject, the field first for hash. Targets >= 44 px. Mono values inside `bdi dir=ltr`. `prefers-reduced-motion` respected (no new motion).

## 3. Acceptance
390x844 and 1440x900, fa/en, light/dark, states: pending, processing (incl. stuck notice), claim confirm, empty, sent, rejected. No horizontal scroll on a phone; the address wraps, never truncates, in the processing block; the amount shown equals the amount copied.
