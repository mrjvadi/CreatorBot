# «ربات جدید» (`#/new`, buy flow) — overrides

> `pages/NewBot.tsx`. Screenshots: `new-bot-{phone,desktop}-fa-{light,dark}.png`. Only the first step (product) could be captured with the dev catalogue (2 products); plan/token/done steps are audited from code.
> Skill: `stepper wizard progress` → "show step X of N" (Feedback › Progress Indicators); `form validation` → submit feedback / labels.

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | Step indicator is a wrapping row of dots + dashes: on phone it breaks into two lines with a dangling connector («— تأیید»), no "step 1 of 4" text. | `new-bot-phone-fa-dark.png` | `multi-step-progress` |
| 2 | Step names mix voices: «محصول را انتخاب کنید», «پلن را انتخاب کنید», «توکن ربات», «تأیید» (imperative, imperative, noun, noun). The 4th step «تأیید» is the *result*, not a confirmation step. | `new-bot-desktop-fa-light.png` | `consistency`, `content-priority` |
| 3 | Product choices are full-width buttons with a chevron at the far end and a tiny description; no illustration of what the product does, no price hint, no "from X". Desktop shows two cards left-aligned with lots of dead space. | `new-bot-desktop-fa-light.png` | `visual-hierarchy`, `whitespace-balance` |
| 4 | Product descriptions are English strings from the catalogue («Dev stack uploader bot») inside a Persian UI (data issue, but the UI has no fallback or truncation rules). | `new-bot-desktop-fa-light.png` | `consistency` |
| 5 | Plan step: one button holds title, version, price, five pills in a row (term, renewable, grace, platform buttons, domains) — pills are noise, 12px. The decision data (price, term, what you get) is not scannable. | `NewBot.tsx` | `content-priority`, `compact-label-overflow` |
| 6 | Token step: the user must leave to @BotFather with no instructions; only a one-line lead. Field has Latin `123456789:AA…` placeholder; no inline validation of the token format; the submit sits at the bottom, on phone it is below the fold with the summary above it. | `NewBot.tsx` | `form-labels`, `error-recovery`, `progressive-disclosure` |
| 7 | Summary (product / plan / term / total) is a 4-box grid *between* the fields and the button, so the total — the thing to confirm — is visually weakest. | `NewBot.tsx` | `visual-hierarchy` |
| 8 | Insufficient funds: the error notice says top up, link goes to the wallet and **loses** the form state (token typed). | `NewBot.tsx` | `redundant-entry`, `error-recovery` |
| 9 | Done state: a card with a title and «برو به ربات‌ها»; no live progress (the bot is "starting"), no link to the new bot. | `NewBot.tsx` | `loading-states`, `escape-routes` |
| 10 | Back at product step does not exist if only one product (OK), but breadcrumbs «ربات‌های من › ربات جدید» + h1 + steps stack 3 headers before content on phone. | `new-bot-phone-fa-dark.png` | `content-priority` |

## 2. Redesign

### 2.1 Structure
Flow = **3 steps + result**: 1 «انتخاب ربات» → 2 «انتخاب طرح» → 3 «اتصال توکن و پرداخت»; then a result screen (not a step).
- **Header**: back link (phone) / breadcrumb (desktop), h1 «ساخت ربات جدید». No lead.
- **Stepper** (`<ol aria-label>` with `aria-current="step"`): phone = compact bar «مرحلهٔ ۲ از ۳ — انتخاب طرح» + 3-segment progress bar (fits 390 on one line); desktop = horizontal stepper with numbered dots, labels visible, completed steps are links to go back.
- **Step 1 — product**: grid of **selectable cards** (radio-card semantics: `role=radiogroup`), 1 col phone / 2–3 cols desktop; each: icon, name 18/600, 2-line description, «شروع از ۱ TON» (cheapest plan) and «رایگان» if applicable. Selecting advances (or a single bottom «ادامه» if descriptions need reading — prefer click-to-advance with Back always available). If the catalogue has one product, skip step 1 (already done) and show its card as a header summary.
- **Step 2 — plan**: plan cards side by side on desktop (comparison), stacked on phone. Each card: plan name, **price large with «برای ۳۰ روز»**, 3–4 benefit lines with check icons (renewable, grace days, domains up to N, platform buttons «بدون دکمهٔ تبلیغاتی» / «با ۱ دکمهٔ تبلیغاتی») — not chips. Cards where the benefit differs from others highlight the difference (`ok` check vs muted dash). Select = radio, then **sticky bottom bar** on phone with «ادامه» (primary) and the price.
- **Step 3 — token & pay**:
  1. Mini guide (disclosure, **open by default on first use**): «۱) در تلگرام به @BotFather پیام بدهید ۲) /newbot را بزنید ۳) توکن را کپی و اینجا بچسبانید» with a button «باز کردن @BotFather» (t.me link).
  2. Field «توکن ربات» (Mono, LTR, paste button «چسباندن», format check on blur: `^\d+:[\w-]{30,}$` → «این شبیه توکن ربات نیست»), field «نام ربات (اختیاری)».
  3. **Order summary card** under the fields: product · plan · term, **total big**, wallet balance «موجودی شما: ۴ TON» and result «پس از خرید: ۳ TON»; if short: danger text «۲ TON کم دارید» + «شارژ کیف پول» which opens the wallet with `?return=/new` so the form (kept in `sessionStorage`) is restored.
  4. Primary **«پرداخت و ساخت ربات»** (or «ساخت رایگان»), loading label «در حال ساخت…», Back (secondary).
- **Result screen**: success: animated-free check icon, «ربات شما در حال راه‌اندازی است», status chip that polls (starting → سالم), buttons «مشاهدهٔ ربات» (primary, to its page) and «ساخت ربات دیگر». Refused/failed: danger notice with human reason + «شارژ کیف پول» / «تلاش دوباره».

### 2.2 States
Loading catalogue skeleton (3 cards); empty catalogue → EmptyState «فعلاً محصولی برای فروش نیست»; token invalid (from server) → error under the token field, not a top notice; duplicate submit guarded by the existing form key; `purchase_in_flight` → info notice + link to purchases.

### 2.3 Phone vs desktop
Phone: one column, sticky bottom action bar above the tab bar (hide the tab bar during the flow to avoid two bars? — **keep the tab bar, stack action bar above it** per `fixed-element-offset`). Desktop: two-column step 3 (form left, order summary sticky right).

## 3. Acceptance
390/1440, fa/en, light/dark, each step + result (success, refused) + invalid token + insufficient funds + single-product catalogue. Stepper fits one line at 390; summary total is the largest text in step 3; token field accepts paste; returning from wallet restores the typed token; no horizontal scroll; every choice card ≥ 44px and keyboard-selectable with arrow keys.
