# «کیف پول» (`#/wallet`) — overrides

> `pages/Wallet.tsx`. Screenshots: `wallet-{phone,desktop}-fa-{light,dark}.png`, `wallet-{phone,desktop}-en-light.png`.

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | Balance — the page's main fact — is three equal tiles: «قابل خرج TON ۴», «TON TON ۴» (asset name twice: as label and inside the value), «CREDIT CREDIT ۰». Duplicate numbers, no hierarchy. | `wallet-phone-fa-light.png`, `wallet-desktop-fa-light.png` | `visual-hierarchy`, `content-priority` |
| 2 | Money is written «TON ۴»: unit first, in a 28px bold line; in RTL the unit and Persian digit are reversed vs natural «۴ TON». | `wallet-phone-fa-light.png` | `number-tabular` |
| 3 | The form (top-up request) is a card with 4 equally weighted fields, the primary button is washed out (disabled at 50% opacity) with no reason; amount placeholder `2.5` is Latin in fa. Input borders almost invisible (1.47:1). | `wallet-desktop-fa-light.png` | `color-accessible-pairs`, `form-labels`, `state-clarity` |
| 4 | **How to actually pay is missing**: «کارت به کارت» / «Crypto» are options, but no card number / wallet address or instruction is shown; the user must guess. | `wallet-phone-fa-light.png` | `error-recovery`, `progressive-disclosure` |
| 5 | Desktop: history card starts 16px lower than the form card (`.card + .card` margin) and is mostly empty; the two columns have unequal heights. | `wallet-desktop-fa-light.png` | `spacing-scale` |
| 6 | History rows: amount, date, method, reference, state pill — reference in `<code>`; no empty-state action; no grouping. Pending requests (the thing user waits for) are not highlighted. | `wallet.md` code | `content-priority` |
| 7 | «موجودی آزمایشی است و پول واقعی نیست.» is a lead under the title: a major caveat shown as small grey text. | `wallet-phone-fa-light.png` | `visual-hierarchy` |
| 8 | After sending a request only a toast confirms; the new request is not scrolled into view / highlighted. | code | `submit feedback` |

## 2. Redesign

### 2.1 Structure
1. **PageHeader**: h1 «کیف پول». If the environment is a test balance: a persistent **warn banner** «این موجودی آزمایشی است و پول واقعی نیست» (icon + text), full width, dismissible per session.
2. **Balance card** (one card): label «موجودی قابل خرج», value `۴ TON` (28/700 tabular, unit 16 muted after), and underneath a quiet row listing other assets «CREDIT ۰» (only when non-zero or ≥ 2 assets; zero balances of unused assets hidden behind «همهٔ دارایی‌ها»). Primary button **«افزایش موجودی»** scrolls/opens the top-up form (on phone opens a full-width inline panel; on desktop the form is already visible so the button is hidden).
3. **Two-column desktop (7/5)**: left «افزایش موجودی», right «تراکنش‌های اخیر». Phone: form collapsed behind the button, history first (what the user usually checks).
4. **Top-up form** as a 3-step micro-flow in one card, no nested boxes:
   - Amount (Mono LTR, inputMode decimal, suffix asset select inside the field, quick chips «۱ · ۵ · ۱۰ TON»), helper «حداقل ۰٫۵ TON» (if a minimum exists).
   - Method: segmented control «کارت به کارت · ارز دیجیتال · سایر» (radio buttons, 44px).
   - **Pay instructions** appear after choosing the method: destination (CopyField: card number or wallet address + owner name, with network for crypto), exact amount to send (CopyField), «مبلغ را واریز کنید، بعد شناسهٔ رسید را بنویسید».
   - Reference field «شناسهٔ رسید یا تراکنش» (required for crypto; optional otherwise).
   - Button **«ثبت درخواست»** disabled with a visible reason below it («مبلغ را وارد کنید») rather than silent opacity.
   After submit: the form collapses to a success notice «درخواست ثبت شد؛ بعد از تأیید اپراتور موجودی شما به‌روز می‌شود (معمولاً تا چند ساعت)» and the new row is highlighted in history.
5. **History** (ResponsiveList): row = amount (tabular) + state chip (در انتظار / تأیید شد / رد شد) + date relative («امروز ۱۴:۰۵») + method; reference in Mono (CopyField-inline); operator note shown on rejected rows as a danger line «دلیل: …». Pending rows first and with a warn chip; rejected rows offer «ثبت دوباره» pre-filling the form. Empty: EmptyState «هنوز درخواست شارژی ندارید» with the «افزایش موجودی» action.

### 2.2 States
Loading: balance + list skeleton. Error: inline `ErrorState` per card. Validation: errors under the field on blur («مبلغ باید عددی مثبت و حداکثر ۹ رقم اعشار باشد»; accept Persian digits and «٫»). Submitting: button loading. Asset list of one → no select, show as suffix.

### 2.3 Phone vs desktop
Phone: balance card, then history, then collapsed form; instructions CopyFields stack. Desktop: side by side with equal heights; history scrolls inside up to 480px only if > 10 rows (otherwise page scroll).

## 3. Acceptance
390/1440, fa/en, light/dark: zero balance + no history; balance + history with pending/approved/rejected; form with errors; crypto instructions open; submitting; success highlight; test-balance banner. Balance is the most prominent text; no duplicated asset name; both columns top-aligned; primary button state always explained; contrast of input borders ≥ 3:1.
