# Bot page — «آدرس و دامنه» (Address & domain) — overrides

> **PROJECT:** Bot Platform Console · **Page type:** console settings section
> Rules here override `MASTER.md` for this section only.
> Owner feedback 2026-10-31: the first version "is not good at all" — redesign with this skill.

## 1. Audit of v1 (what is wrong, by skill rule)

| # | Problem in v1 | Rule |
|---|---|---|
| 1 | Boxes inside boxes: card → address box → domain card → yellow alert → records table. Five nested borders; nothing reads as primary. | `visual-hierarchy`, `whitespace-balance`, Swiss style (structure by space and type, not borders) |
| 2 | The same fact said three times for a pending domain: pill «منتظر تنظیم DNS» + paragraph + yellow alert «رکورد TXT هنوز پیدا نشد». | `progressive-disclosure`, `content-priority` |
| 3 | DNS setup is a multi-step task (TXT → CNAME → certificate) shown as a flat table; the user cannot see which step is done and which is next. | `multi-step-progress`, `error-recovery` |
| 4 | Phone: the records table collapses into tall stacked blocks repeating «نوع / نام / مقدار»; long values break mid-token next to a detached copy button. Very long scroll for two domains. | `mobile-first`, `content-priority`, `long-token-wrapping` |
| 5 | The add form sits at the very bottom, after every domain; the empty state has no action. The section's primary action is the last thing seen. | `primary-action`, `empty-states` |
| 6 | Desktop paragraphs run the full card width (~1100px). | `line-length-control` (≤ 70ch) |
| 7 | Body text is 13–14px on phone. | `readable-font-size` (16px on mobile) |
| 8 | Dark mode: the olive alert panel is low-contrast and heavy. | `color-dark-mode`, `color-accessible-pairs` |
| 9 | «حذف» floats alone at the far edge; actions do not form a group. | `destructive-nav-separation` with a consistent action row |

## 2. Redesign

### 2.1 Structure (top to bottom)
1. **Section header**: title «آدرس و دامنه» + one-line purpose (≤ 70ch) + on the inline-end the single primary button **«افزودنِ دامنه»** (disabled with reason when at the plan limit; hidden with a notice when the plan allows none). Usage text under the title: «۱ از ۳ دامنه».
2. **Main address** — a quiet summary row, not a box: label «آدرسِ اصلی», the URL large in JetBrains Mono (LTR), then two buttons «کپی» and «باز کردن» (text labels on desktop, accessible names on phone). If the main address is a custom domain, a muted second line shows the default address (also copyable). If it is the default, one muted line explains it always works.
3. **Domain list** — rows separated by a hairline divider, no card per row:
   - Row head: host (Mono, LTR; wraps on phone) · status chip (icon + text + colour) · «آدرسِ اصلی» badge when canonical · a «جزئیات» disclosure for anything not active.
   - **Active** rows are one line plus actions; nothing else.
   - **Not active** rows open on their **setup checklist** (2.2) instead of table + alert.
   - Actions in one aligned row: secondary «بررسیِ دوباره», secondary «آدرسِ اصلی کن» (when allowed), and the destructive text button «حذف» last, separated by space. On phone the actions go under the row as a full-width group; «حذف» last.
4. **Add domain** — progressive disclosure: the header button opens an inline panel at the TOP of the list (not at the bottom): label, helper text, input (LTR, ≥ 44px), submit + cancel. After success the new row is focused and opened on its checklist.
5. **Empty state** — icon, one sentence on why, and the same «افزودنِ دامنه» action.

### 2.2 Setup checklist (replaces table + alert)
Three numbered steps, each one line with a state icon (done / waiting / problem — SVG, not emoji) and text:
1. **«رکوردِ TXT را بسازید»** — copy fields (2.3) for Name and Value.
2. **«دامنه را به ما وصل کنید (CNAME)»** — copy fields for Name and Target; apex note only when relevant.
3. **«HTTPS آماده می‌شود»** — done automatically once 1 and 2 are done.
The failure reason (from the `failure` code) appears **inside the step it belongs to** (txt_missing → step 1, not_pointing_here → step 2) as one short sentence + what to do. No separate alert box. Under the steps: «تغییراتِ DNS ممکن است چند دقیقه تا چند ساعت طول بکشد» + «آخرین بررسی: …».

### 2.3 Copy field (new component, reused for every technical value)
A read-only field ≥ 44px high: small label above (e.g. «نام»), value in Mono LTR inside the field (`overflow-wrap:anywhere` on phone), copy icon button INSIDE the field at the inline-end with an accessible name («کپیِ نامِ رکوردِ TXT»). On copy: the icon becomes a check for ~1.5s + polite live region «کپی شد». The value stays selectable for manual copy.

### 2.4 Visual rules for this section
- No nested borders: at most the outer card border; inside, structure by spacing (16/24/32) and hairline dividers.
- Paragraph width ≤ 70ch; body 16px on phone, 15–16px desktop; secondary 14px; 12px only for timestamps.
- Status chips: pending = amber, verified = blue, active = green, dangling = red; each with icon + text; in dark mode tinted backgrounds with ≥ 4.5:1 text, never solid saturated fills.
- Destructive actions use the danger token and come last in the action row.
- Touch targets ≥ 44px; visible focus ring (2px token colour, 2px offset) on every interactive element; exactly one primary button in the section.
- Motion: only the disclosure expand/collapse (≤ 200ms, transform/opacity; none under `prefers-reduced-motion`).

## 3. Acceptance (screenshot review)
Review at 390×844 and 1440×900, fa and en, light and dark, in these states: empty; one pending (txt_missing); one verified (not pointing); one active main + one active not-main; preferred-but-dangling; at plan limit; plan with 0 domains; add panel open with a validation error. For each: hierarchy obvious at a glance, no horizontal scroll, no repeated message, primary action visible without scrolling on desktop, contrast OK in dark.
