# «بیشتر» (`#/more`, phone overflow + account) — overrides

> `pages/More.tsx`. Screenshots: `more-{phone,desktop}-fa-{light,dark}.png` (on desktop the page is reachable by URL but not linked).

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | It is a junk drawer: two customer links, then the entire operator menu (6 items with names that duplicate the customer ones: «خریدها», «تبلیغات»), then the account card. No grouping meaning. | `more-phone-fa-light.png` | `content-priority`, `consistency` |
| 2 | Account card: id code, «ادمین» badge, a native language select, a theme icon, and a red «خروج» with an empty `<span/>` spacer — five controls with no labels («زبان»/«پوسته» missing). | `more-phone-fa-light.png` | `form-labels`, `visual-hierarchy` |
| 3 | «خروج» (destructive) sits in the same card as the preferences with no confirmation and no separation. | `more-phone-fa-light.png` | `destructive-nav-separation` |
| 4 | The 'Platform admin' label is a 12px uppercase caption inside a card with no padding of its own. | `more-phone-fa-light.png` | `font-scale` |
| 5 | On desktop the route still exists and shows a phone-style list with nothing meaningful (dead page if someone lands there). | `more-desktop-fa-light.png` | `escape-routes` |

## 2. Redesign
`#/more` becomes the **phone "حساب و بیشتر" page**; on desktop it redirects to `#/` (the sidebar already has all of it).

### 2.1 Structure (phone)
1. **Account header**: initial circle, Telegram name, `id` in Mono, role chip «مدیر پلتفرم» for operators.
2. **«خدمات»** list group (one hairline-separated list, 56px rows, icon + label + chevron): «تبلیغ کردن» (+ short description «کانال خود را معرفی کنید»).
3. **«مدیریت پلتفرم»** group (operators only, separate heading, different icon tint): نمای کلی · ربات‌های کاربران · خریدهای کاربران · سرورها · درخواست‌های شارژ (with pending-count badge) · مدیریت تبلیغات.
4. **«تنظیمات»** group: «زبان» row → bottom-aligned segmented control (فارسی | English) *or* an inline radio list, «پوسته» row → segmented (روشن | تیره | خودکار). Both labelled.
5. **«خروج از حساب»**: last row, danger text, separated by 24px of space and a hairline; tap opens a Confirm «از حساب خارج شوید؟» with «خروج» / «ماندن».

### 2.2 States
Non-operator: group 3 absent. Loading: not applicable (uses `me` already loaded). Offline: no change.

### 2.3 Phone vs desktop
Phone only. The same account actions live in the sidebar account menu on desktop (shell.md).

## 3. Acceptance
390×844 fa/en light/dark, as operator and as customer. All preference controls have visible labels; logout needs a confirm; operator group visibly distinct and named differently from the customer group; row height ≥ 56; tab bar highlights «بیشتر» on every one of these destinations.
