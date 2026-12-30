# Operator «درخواست‌های شارژ» (`#/admin/topups`) — overrides

> `Admin.tsx` `AdminTopupsPage` + `Wallet.tsx` `TopupRow`. Screenshots: `admin-topups-{phone,desktop}-fa-{light,dark}.png` — **only the empty state** exists in the dev data (no top-up requests); rows with Approve/Reject are audited from code.

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | The only filter is a bare switch «فقط در انتظار» in the header, right-aligned like a button; its label is separated from the control by the page width on desktop. | `admin-topups-phone-fa-light.png` | `form-labels`, `visual-hierarchy` |
| 2 | Empty state «درخواستی نیست.» is a big white card with a faded icon: for the operator's most urgent queue, a clear "all done" message would be better, and it needs the filter hint («برای دیدن سابقه، فیلتر را بردارید»). | `admin-topups-phone-fa-light.png` | `empty-states` |
| 3 | A pending row (from code) = amount, date · method · reference · note, state pill, then **«تأیید» as a ghost button and «رد» as a text-danger button** — approving money is a ghost action and rejection has equal weight; no user id shown on pending rows (only on decided ones). | `Admin.tsx`, `Wallet.tsx` | `primary-action`, `destructive-nav-separation` |
| 4 | The operator cannot verify what they approve: no user context (current balance, past top-ups, name), the receipt reference is plain text. | code | `content-priority` |
| 5 | Approve/Reject use the generic Prompt with a free-text note; for reject «reason» is required but nothing says so; no preset reasons. | code | `form-labels`, `error-feedback` |
| 6 | No batch handling and no live indication of new requests; the count of pending requests is not in the nav. | `shell.md` | `contextual-live-badge-updates` |

## 2. Redesign
1. **PageHeader**: h1 «درخواست‌های شارژ», lead «بررسی و تأیید پرداخت‌های کاربران.»; count chip «۳ در انتظار».
2. **Tabs (segmented)**: «در انتظار (۳)» · «تأیید شده» · «رد شده» · «همه» (replaces the switch); search by user id / reference.
3. **Queue rows** (`ResponsiveList`): amount large (tabular, `۲٫۵ TON`), user (Mono id + copy + «سابقه» link), method, relative date «۲ ساعت پیش», reference (CopyField inline; link out if it is a tx hash with a known explorer), **age chip** (warn after 24 h). Actions: primary **«تأیید»** (solid, success-neutral accent), secondary danger **«رد کردن»** — separated by space, in that order; on phone the actions are a two-button row under the details.
4. **Approve** dialog: summary card (amount, user, method, reference), consequence «۲٫۵ TON فوراً به کیف پول کاربر اضافه می‌شود», optional note, button «تأیید و افزودن به کیف پول». **Reject** dialog: required reason with presets chips («رسید نامعتبر», «مبلغ مطابقت ندارد», «تکراری», …) + free text; validation visible; button «رد درخواست».
5. After a decision: row leaves the queue with a toast «درخواست تأیید شد» + «برگشت» (undo only if the backend supports it; otherwise omit).
6. Empty (pending tab): ok-tone EmptyState «همهٔ درخواست‌ها بررسی شده‌اند» + link «مشاهدهٔ تأیید شده‌ها». Other tabs: simple «موردی نیست».
7. Nav badge: sidebar/«بیشتر» show the pending count (live, announced politely).

### 2.2 States
Loading skeleton rows; error inline; busy action disables both buttons of that row; double-click guarded.

### 2.3 Phone vs desktop
Phone: cards with the two action buttons full-width; tabs scroll horizontally with edge fade. Desktop: table (amount · user · method · reference · age · actions).

## 3. Acceptance
390/1440 fa/en light/dark: empty queue; 3 pending (one > 24 h); approved/rejected tabs; approve dialog; reject dialog with missing-reason error; wide reference string wrapping. Approve is visually the primary action and reject clearly separate; the operator can see user + reference without opening a dialog.

---

# Addendum 2026-11-01 — تب «واریزهای تطبیق‌نیافته» (`#/admin/topups?status=deposits`)

> `Topups.tsx` (`AdminTopupsPage`) + `Deposits.tsx` (`DepositsPanel`). Data: `GET /api/admin/deposits` → creator `svc.v1.creator.admin.deposits`. Screenshots: `scratchpad/final/admin-deposits-{phone,desktop}-fa-{light,dark}.png`. Follows MASTER.md; reuses DataTable, StatusChip, SearchBox, CopyButton, `shortRef()`, `usePageSize()`, Notice, FilterChips.

## A. Purpose
Everything the TON watcher saw and did **not** pay (no memo, unknown memo, underpaid, bounced, …) used to be visible only in SQL. The operator needs to see who paid, how much, and which request it might belong to, and whether the chain and the ledger still agree.

## B. Layout (top to bottom)
1. **Fifth tab** after «همه»: «واریزهای تطبیق‌نیافته» (en «Unmatched deposits»). Switching tabs clears `q`/`page`/`outcome`. The state tabs keep their own pagination.
2. **Balance check** (one Notice, tone by status): title in words («دفتر و زنجیره هم‌خوانند» / «دفتر بیش از موجودیِ آدرس واریز بدهکار است»…), a 4-cell grid **روی زنجیره · اعتبار داده‌شده · تطبیق‌نیافته · تفاوت** (2×2 on a phone, 1×4 from 960 px), then «آخرین بررسی ۵ دقیقه پیش». Tones: `ok` ok, `surplus`/`error` warn, `shortfall` **error (danger)**, `lagging` info. Without a run yet: info Notice; watcher off: info Notice.
3. **Read-only notice** (info): «فقط‌خواندنی. برای تعیین‌تکلیف، درخواست مربوط را تأیید کنید یا با پرداخت‌کننده تماس بگیرید.» There is no credit action on this tab by design.
4. **Toolbar**: FilterChips (default «اعتبار داده نشده» = everything but credited · کمتر از مبلغ · بدون memo · memo ناشناس · برگشت‌خورده · اعتبار داده‌شده · همه), SearchBox (hash, memo or address), live count.
5. **Table / cards**: amount (primary, large) · outcome chip (status) · hash (`shortRef` + copy) · linked top-up «#۱۲» → `#/admin/topups?status=all&q=<memo>` · received time · from address (+copy) · comment (desktop only). On a phone the card shows amount + chip, then hash, top-up link, time; source and comment are desktop-only. The chip's `title` carries the watcher's `detail` sentence.
6. Pagination as the other lists (20 rows on a phone, 50 on desktop).

## C. Outcomes: label (fa / en) and tone

| outcome | fa | en | tone |
|---|---|---|---|
| credited | اعتبار داده‌شده | Credited | ok |
| pending_credit | در حال اعتبار‌دهی | Credit in progress | info |
| underpaid | کمتر از مبلغ درخواست | Underpaid | warn |
| no_memo | بدون memo | No memo | warn |
| unknown_memo | memo ناشناس | Unknown memo | warn |
| wrong_asset | دارایی نادرست | Wrong asset | warn |
| predates_request | قدیمی‌تر از درخواست | Older than the request | warn |
| not_final | هرگز نهایی نشد | Never finalised | warn |
| already_decided | درخواست تعیین‌تکلیف شده | Request already decided | neutral |
| bounced | برگشت‌خورده | Bounced | neutral |
| aborted | ناموفق روی زنجیره | Failed on chain | danger |
| wallet_refused | کیف پول نپذیرفت | Wallet refused | danger |

Rule: **warn = a person probably paid and is waiting** (act on it), **danger = something is broken** (row tinted), neutral = nothing to do. Colour is never alone: every chip has icon + text.

## D. States
Loading skeleton rows; error with retry; empty on the default filter is the ok-tone message «همهٔ واریزها تطبیق خوردند» (good news, not "nothing here"); empty after a filter/search is «نتیجه‌ای نیست». The list refreshes every 30 s without flashing (`useLive`).

## E. Acceptance
390×844 and 1440×900, fa light and dark: balance check ok and shortfall; rows of at least five outcomes; no horizontal scroll on a phone; the 4-cell grid readable on both; focus ring on chips/copy buttons; hashes and addresses LTR inside RTL text; the top-up link opens the matching request.
