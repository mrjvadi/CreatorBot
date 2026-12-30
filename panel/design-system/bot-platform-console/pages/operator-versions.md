# Operator «نسخه‌ها و به‌روزرسانی» (`#/admin/versions`) — audit + spec

> Written before the code (2026-11-10). Follows MASTER.md and reuses the primitives of `operator-withdrawals.md` / `admin-topups.md` (Tabs, StatusChip, Notice, Dialog, Confirm, Field, `useLive`, `useHashQuery`, `useFail`). Backend: `agentmanager/UPGRADE.md` §5, §10; `platform-contracts/creator/v1/rollout.go`.
> ui-ux-pro-max searches run (`--domain ux`): "progress status long running batch" -> *Progress Indicators* (show progress for multi-step processes: step indicator or bar) and *Submit Feedback* (loading, then success/error); "confirmation dialog destructive abort" -> *Confirmation Dialogs* (confirm before irreversible actions) and *Confirmation Messages* (brief success message). Both are generic; the rollout view, the failure-pause flow and the reason wording below are **project reasoning** grounded in UPGRADE.md, not a verified skill match.

## 1. Audit (what exists, what is missing)

| # | Finding | Evidence | Rule |
|---|---|---|---|
| 1 | The operator cannot see which release any bot runs except by opening «جزئیات ربات» one at a time, and cannot upgrade anything: there is no page, route, nav entry or action. | `Instances.tsx` info dialog shows `version` only | `empty-nav-state`, `content-priority` |
| 2 | Customer `Bot.tsx` says «با تمدید، ربات به آن به‌روز می‌شود» and shows `b.version`; today that promise is false (renewal moved the version without redeploying). After the upgrade path exists the same words would claim "done" while the old container still runs. | `Bot.tsx:49`, UPGRADE.md §1 | `error-clarity`, `state-clarity` |
| 3 | A rollout takes minutes to hours and can stop on its own (first `rolled_back`/`failed` pauses it). The closest model, Withdrawals, is one-shot per row; copying it would hide the live, multi-item nature. A bare spinner is not enough: the operator must see how many are done, how many wait, and *why* it stopped. | UPGRADE.md §5.2 | `progress-indicators`, `loading-states` |
| 4 | Withdrawals/Top-ups show an English-free but terse `reason` as a toast. Rollout reasons (`unhealthy`, `crash_loop`, `config_invalid`, `waiting_migration`, `rollout_active`, `rollback_floor`…) are a closed vocabulary that an operator must act on; showing the raw word, or the English server message, breaks the glossary rule «هیچ کدِ خطای انگلیسیِ خام». | `rules/22-bot-ux.md` §10 web rules | `error-clarity`, `error-recovery` |
| 5 | Abort is final, and pausing/resuming a fleet is consequential, but the closest model has only claim/reject dialogs. They need a consequence sentence and a safe default button. | UPGRADE.md §5.2 | `confirmation-dialogs`, `destructive-emphasis` |
| 6 | Starting a rollout of a risky version with batch 5 means five bots can be down at once and a bad image touches five before the policy pauses. The form must default to 1 and say why. | UPGRADE.md §3 (health-gate limits accepted, "operator page recommends batch=1") | `input-helper-text`, `progressive-disclosure` |
| 7 | Releasing / linking a version is refused until its migration succeeded on every server. Without a place to run «آماده‌سازی» and see per-server status, the operator meets the refusal elsewhere with no way forward. | supervisor decision, brief | `error-recovery` |
| 8 | Every status needs icon + text + colour, tabular numbers, long ids wrapped, Mono LTR for versions; the existing chips already do this. | `StatusChip`, withdrawals.css | `color-not-only`, `number-tabular`, `long-token-wrapping` |

## 2. Spec

### 2.1 Page and nav
- Route `#/admin/versions` (optional `?product=<slug>` filter chip, `?rollout=<id>` opens that rollout's view). Operator only (`Forbidden` otherwise). Nav entry «نسخه‌ها و به‌روزرسانی» (icon `PackageCheck`) in the platform list after «برداشت‌ها»; a warn dot-count of active rollouts is **not** added (no cheap source; the page itself shows it).
- Header: h1 «نسخه‌ها و به‌روزرسانی», lead «هر محصول چه نسخه‌ای دارد، چند ربات کدام را اجرا می‌کند، و به‌روزرسانی ربات‌ها.».
- Order of content for each product (one Card per product, 1 column, max-width 1040): **header -> active rollout (if any) -> versions list -> history (collapsed)**. Active rollout comes first because it is what needs attention.

### 2.2 Product card
- Header: product title · «ساخته‌شده با پایگاه‌داده» Badge only if `migrates` · chip «N ربات عقب است» (warn, only when `behind > 0`; with the icon) or «همه به‌روزند» (ok). Actions (right/start side): primary «شروع به‌روزرسانی» (disabled with a visible reason when a rollout is active: «یک به‌روزرسانی در جریان است»), secondary «آماده‌سازی نسخه».
- Versions: a table >= 640 px, stacked cards on a phone. Columns: نسخه (Mono LTR, + chips «آخرین», «پیش‌نویس»), ربات‌ها «۸ از ۱۰ سالم», سرورها, کف بازگشت. Newest first. Draft versions are listed (the operator prepares them before release) with the neutral «پیش‌نویس» chip.
- Servers cell (progressive disclosure, a `<details>`-style row on the card): per server: id (Mono) · image «image دارد / ندارد» (ok / warn chip, icon+text) · migration chip: pending «در انتظار» (neutral), running «در حال اجرا» (warn), succeeded «انجام شد» (ok), failed «ناموفق» (danger) + the reason in words beneath; `""` = «لازم نیست» muted. If any server has `failed`: an inline danger Notice under the list with the reason sentence and the «تلاش دوباره» action (re-run prepare).
- **Prepare dialog**: pick a version (default the newest unreleased else the latest), one required `Select`; consequence line «مهاجرت پایگاه‌داده روی سرورهای میزبان این محصول اجرا می‌شود. تکرارش بی‌خطر است.»; button «آماده‌سازی». After success the dialog closes and the card shows the per-server status (polls every 5 s while any server is pending/running, else 30 s).

### 2.3 Start-rollout dialog
Fields: **از نسخه** (Select: «هر نسخهٔ قدیمی‌تر» default + each version; helper «اگر نسخهٔ هدف زودتر از بقیه ثبت شده، نسخهٔ مبدا را مشخص کنید.» — version order is `created_at`), **به نسخه** (Select of released versions, default the Latest; required), **تعداد هم‌زمان** (stepper 1–50, default **1**; helper «برای نسخه‌های پرریسک یا تغییر دیتابیس ۱ بگذارید؛ اگر نسخه خراب باشد، تا پیش از توقف همین‌قدر ربات هم‌زمان قطع می‌شود.»; when > 1 and the target `migrates`/`behind` large a warn line repeats it), **شامل ربات‌های در مهلت تمدید** (Switch, default **on**; helper «ربات‌های متوقف‌شده هرگز روشن نمی‌شوند.»). Downgrade (target older than a source) is **not** offered in this form: the hub passes `allow_downgrade=false`; a `downgrade_refused` reason is explained. Count line: «ربات‌های هدف را سامانه هنگام شروع می‌شمارد» (we do not know the count client-side; `Behind` is shown as the estimate when from is "any").
Submit «شروع به‌روزرسانی». Errors on the dialog (not toasts): `rollout_active`, `nothing_to_upgrade`, `version_not_released`, `wrong_product`, `downgrade_refused`, `rollback_floor` as plain sentences (§2.6). On success: close, toast «به‌روزرسانی شروع شد», open the rollout view.

### 2.4 Live rollout view
- Header: «۱.۳.۰ ← ۱.۴.۰» (Mono, RTL-safe `bdi dir=ltr`), kind chip, **state chip** (§2.5), `batch N`, created by/time. Refresh every 4 s while running/paused, every 30 s once finished; `aria-busy` on refresh.
- **Progress**: one segmented bar (done / upgrading / rolled back / failed / skipped / pending, each a colour **and** a pattern is not needed because the counts are written under it) with `role=progressbar` (`aria-valuenow=done+skipped+rolled_back+failed`, `max=total`, label «N از M ربات پردازش شد») and a legend row of chips each with icon + word + count. Zero counts are omitted.
- **Failure banner** (state `paused` and `paused_by=failure`): warn/orange Notice, title «به‌روزرسانی متوقف شد», body «اولین مشکل: <instance> — <reason sentence>». Explains the next step: «ربات‌های دیگر دست نخورده‌اند. بررسی کنید، سپس ادامه دهید یا لغو کنید.» `paused_by=operator`: info Notice «توسط <id> متوقف شد.». State `stopped`: danger Notice «به‌روزرسانی با خطا پایان یافت» listing the counts.
- **Actions** (only for unfinished): running -> «توقف» (secondary); paused -> primary «ادامه», danger «لغو». Running also shows «لغو». Each opens a `Confirm`: pause «ربات‌هایی که الان در حال به‌روزرسانی‌اند تمام می‌شوند؛ ربات تازه‌ای شروع نمی‌شود.»; resume «به‌روزرسانی از ربات بعدی ادامه می‌یابد.»; abort (danger, safe default = Cancel) «ربات‌های در صف کنار گذاشته می‌شوند و این کار برگشت ندارد. ربات‌های در حال به‌روزرسانی تمام می‌شوند.» Note field (optional, <=200) on pause/abort.
- **Items**: filter chips by item state (all + the non-empty ones, failed/rolled_back first when present). Each item: bot title/`@username` · server (Mono) · `from -> to` · state chip · **reason sentence** under it for `rolled_back`/`failed`/`skipped`/waiting, **phase word** while upgrading («در حال خاموش‌کردن…», «در حال روشن‌کردن…», «در حال بررسی سلامت…», «در حال تثبیت…», «در حال بازگرداندن…») with an indeterminate pulse that stops under `prefers-reduced-motion`. A `failed`/`rolled_back` item has a row action «تلاش دوباره» (calls single-instance upgrade with the rollout's target; new intent). Paged by «نمایش بیشتر» (100).
- Cards on a phone (1 column), a table >= 720 px.

### 2.5 Status words and tones (glossary §10: green / yellow / orange / red / grey)
| item state | word | tone |
|---|---|---|
| pending | در صف (+ reason waiting_* in words) | neutral (grey) |
| upgrading | در حال به‌روزرسانی | warn (yellow) |
| done | انجام شد | ok (green) |
| rolled_back | برگشت داده شد | orange |
| failed | ناموفق | danger (red) |
| skipped | کنار گذاشته شد | neutral |

| rollout state | word | tone |
|---|---|---|
| running | در حال اجرا | ok |
| paused (operator) | متوقف | warn |
| paused (failure) | متوقف به‌دلیل خطا | orange |
| completed | انجام شد | ok |
| aborted | لغو شد | neutral |
| stopped | با خطا پایان یافت | danger |

«رد شد» is deliberately **not** used for `skipped` (it is red/rejected in the glossary). Migration: pending در انتظار (grey) · running در حال اجرا (yellow) · succeeded انجام شد (green) · failed ناموفق (red). Unknown state or reason -> a neutral chip with the generic sentence «وضعیت ناشناخته»; never the raw English.

### 2.6 Reasons in plain Persian (one sentence each; unknown -> «دلیل مشخص نیست؛ لاگ agent را ببینید.»)
- Agent: `unhealthy` نسخهٔ تازه در مهلت بررسی سالم نشد · `unstable` سالم شد ولی در مهلت بررسی ناپایدار ماند · `crash_loop` نسخهٔ تازه مدام بسته شد · `config_invalid` نسخهٔ تازه تنظیمات این ربات را نپذیرفت · `unsupported` نسخهٔ تازه نمی‌تواند به این ربات سرویس بدهد · `start_failed` نسخهٔ تازه روشن نشد · `stop_failed` نسخهٔ قدیمی خاموش نشد؛ چیزی تغییر نکرد · `image_not_present` image روی سرور نیست · `rollback_unhealthy` بعد از بازگشت هم نسخهٔ قبلی سالم نشد؛ ربات ممکن است خاموش باشد · `previous_lost` نسخهٔ قبلی از بین رفته؛ ربات ممکن است خاموش باشد · `instance_gone` ربات در همین حین حذف شد.
- Creator: `already_current` همین نسخه را دارد · `not_running` ربات متوقف است و روشن نمی‌شود · `instance_removed` ربات حذف شده · `aborted` به‌روزرسانی لغو شد · `superseded` در همین حین به نسخهٔ جدیدتری رفت · `waiting_server` منتظر سرور (آخرین گزارش قدیمی است) · `waiting_image` منتظر رسیدن image به سرور · `waiting_migration` منتظر مهاجرت پایگاه‌داده · `agent_silent` سرور پاسخ نداد · `server_unreachable` سرور در دسترس نیست · `image_not_on_server` image روی سرور نیست · `migration_failed` مهاجرت پایگاه‌داده روی سرور ناموفق بود · `refused` سرور فرمان را نپذیرفت.
- Request refusals (`ApiError.reason`): `rollout_active` برای این محصول یک به‌روزرسانی در جریان است؛ اول تمامش کنید یا لغو کنید · `nothing_to_upgrade` رباتی برای به‌روزرسانی نیست · `version_not_released` این نسخه هنوز منتشر نشده · `wrong_product` این نسخه برای این محصول نیست · `downgrade_refused` نسخهٔ هدف قدیمی‌تر از نسخهٔ در حال اجراست · `rollback_floor` دیتابیس به نسخه‌ای رفته که نسخهٔ هدف نمی‌خواند؛ بازگشت ربات را خراب می‌کند · `no_previous_version` این ربات هرگز به‌روز نشده · `instance_upgrading` همین ربات در حال به‌روزرسانی است · `instance_not_running` ربات متوقف یا حذف شده · `rollout_finished` این به‌روزرسانی تمام شده · `rollout_not_paused` این به‌روزرسانی متوقف نیست.
- **Release / plan-link refusal** (creator refuses while a migration has not succeeded on every server that hosts the product): shown plainly wherever it surfaces on this page (prepare result, version row): «این نسخه تا وقتی مهاجرت پایگاه‌داده روی همهٔ سرورها انجام نشده منتشر یا به پلن وصل نمی‌شود.» + the per-server rows tell which server is missing. There is no release button in this package (creator/plans own it); the sentence is the explanation next to the «آماده‌سازی» action and for any `migration_not_ready`-style reason the page maps to it.

### 2.7 Single instance (operator Instances list + info dialog)
- ActionMenu gains «به‌روزرسانی…» and «بازگشت به نسخهٔ قبل» (disabled with reason «این ربات هرگز به‌روز نشده» when `prev_version` is empty; disabled «در حال به‌روزرسانی» while `upgrade.state=upgrading`). Info dialog shows: نسخهٔ در حال اجرا, نسخهٔ پلن (when different), نسخهٔ قبلی, and the last upgrade attempt (state chip + target + reason sentence).
- Upgrade dialog: Select of the product's released versions except the current (default the plan version else Latest), consequence «ربات چند ثانیه قطع می‌شود و در صورت مشکل خودکار برمی‌گردد.»; checkbox «اجازهٔ نسخهٔ قدیمی‌تر» appears only when the chosen version is older (by `created_at` order from the list). Rollback: Confirm with the previous version named.
- Both create a `single`/`rollback` rollout and link to its view («مشاهده»).

### 2.8 Customer `Bot.tsx`
- Version row: «نسخهٔ در حال اجرا <v>» always the real `b.version`.
- If `b.upgrade` is present and not final (`pending`/`upgrading`) -> info Notice «به‌روزرسانی به‌زودی اعمال می‌شود» (state `upgrading`: «ربات در حال به‌روزرسانی به نسخهٔ <v> است»). It stays until `version` changes (then the Notice vanishes because there is no pending upgrade). Never says "done".
- `plan_version !== version` with no active upgrade: the old «نسخهٔ {v} آماده است — با تمدید…» line stays only until a renewal enqueues the item; if `upgrade.state` is `rolled_back`/`failed` -> neutral «ربات با نسخهٔ فعلی ادامه می‌دهد؛ به‌روزرسانی انجام نشد و تیم ما بررسی می‌کند.» (no reason, no raw words; the hub also strips reason/phase/rollout id from the customer JSON).
- No button for the customer.

### 2.9 States and a11y
Loading skeleton cards; error with retry; empty (no products) «محصولی ثبت نشده است»; no rollout -> the card says «به‌روزرسانی در جریان نیست» and shows the history. Every chip icon+text; targets >= 44 px; dialogs focus the safe button first for abort and the first field for forms; `role=progressbar` with a text label; polling pauses when the tab is hidden (reuses `useLive`); no new motion except the upgrading pulse (disabled under reduced motion). Hub-made idempotency: the page makes a random `intent` nonce when a dialog opens and reuses it for retries inside that dialog; the operator id and the key come from the session in the hub.

## 3. Acceptance
390x844 and 1440x900, fa/en, light/dark; states: no rollout, running, paused with a failure, completed, prepare pending, prepare failed. No horizontal scroll on a phone; versions/ids wrap, never truncate; counts in the legend equal the bar.
