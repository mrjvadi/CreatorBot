# Login (`/login`) — overrides

> `App.tsx` `Login`, `TelegramWidget`. Screenshots: `login-{phone,desktop}-fa-{light,dark}.png`. In the headless capture the Telegram widget script (`telegram.org`) did not load, so the card shows an **empty gap where the button should be**. That empty state is itself an audit finding (the widget is blocked or slow for many users, including behind filtering).

## 1. Audit

| # | Problem seen | Evidence | Rule |
|---|---|---|---|
| 1 | The widget area is blank when the script fails or is slow: the card shows title, lead, a gap, and the privacy footnote — no button, no error, no fallback. | `login-phone-fa-dark.png`, `login-desktop-fa-light.png` | `loading-states`, `error-recovery`, `escape-routes` |
| 2 | Desktop: **no language or theme switch** (top bar is hidden ≥ 960px but Login reuses it); card is pinned to the top of a huge empty page (margin 48px). | `login-desktop-fa-light.png` | `consistent-help`, `visual-hierarchy` |
| 3 | The card says nothing about the product («پلتفرم ربات»: rent Telegram bots); first-time visitors get no value statement; the footnote is 12.5px grey. | `login-phone-fa-dark.png` | `content-priority`, `readable-font-size` |
| 4 | Title «ورود با تلگرام» duplicates the button's own label; lead «با همان حسابی وارد شوید که ربات‌ها را با آن اجاره می‌کنید.» is long-winded. | `login-desktop-fa-light.png` | copy |
| 5 | If `next` is unsafe it silently becomes `/`; if the auth call fails there is no message on return (`/login?error=…` not surfaced). | `App.tsx` | `error-feedback` |
| 6 | Widget iframe cannot follow the dark theme (always light) → a white button on a dark card. (Widget limitation; mitigate with a surrounding light chip.) | general | `color-dark-mode` (general guidance) |

## 2. Redesign

### 2.1 Structure (centred single column, `max-width: 420px`, vertically centred on desktop with `min-height: 100dvh`)
1. **Top-end corner**: language segmented switch + theme toggle (visible on every size; reuse the account-menu parts).
2. **Brand block**: mark + «پلتفرم ربات» (h1), one-line value statement: «ربات‌های تلگرام را در چند دقیقه اجاره کنید و مدیریت کنید.»
3. **Sign-in card**: heading «ورود» (h2), then the Telegram widget **inside a fixed-height slot (48px)** so nothing jumps; while loading show a skeleton button; if the script has not rendered after ~6s show a `Notice` «دکمهٔ ورود بارگذاری نشد. اینترنت خود را بررسی کنید یا از ربات تلگرام وارد شوید.» with two actions: «تلاش دوباره» and «ورود از طریق ربات» (a link `t.me/<bot>?start=login`, product decision: requires a one-time-link flow; if not available, omit and keep retry only).
4. **Footnote** (14px, `--muted`, ≤ 50ch): «تلگرام فقط شناسه و نام شما را می‌دهد. رمز یا شمارهٔ شما به ما نمی‌رسد.»
5. Return with error (`?error=`): danger notice above the widget «ورود انجام نشد. دوباره تلاش کنید.»; session-expired: info «نشست شما تمام شده؛ دوباره وارد شوید.»
6. Footer links: «شرایط استفاده» / «پشتیبانی» if they exist (otherwise nothing).

### 2.2 States
Loading config: skeleton button. Config error: notice with retry. Widget failure: see 3. Already signed in: redirect to `next`.

### 2.3 Phone vs desktop
Phone: card is borderless on `--bg` (no nested box), content starts 15vh from top. Desktop: bordered card centred, background `--bg`; switches pinned to the top corner.

## 3. Acceptance
390/1440 fa/en light/dark, states: widget loaded (mock iframe), loading, widget failed, config error, `?error=`. No layout jump when the widget appears; switches present at both sizes; footnote ≥ 14px and ≥ 4.5:1; keyboard can reach switches and retry; widget slot never collapses to nothing.
