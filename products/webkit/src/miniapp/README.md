# webkit/miniapp: the shared parts of a bot's customer web app (Telegram Mini App)

Written once, used by every product's `webapp/`. No sentences and no product words here.

| File | Gives |
|---|---|
| `telegram.ts` | own small bridge (no script from telegram.org): launch data, theme, BackButton, haptics, links, Stars invoice, safe areas |
| `theme.ts` | follows `--tg-theme-*`, sets `data-theme` for the kit tokens |
| `client.ts` | session from the launch data (token in memory), get/post/upload, `ApiError` |
| `attempts.ts` | one idempotency key per money attempt, kept until the server judged it |
| `router.tsx` | screen stack (the URL hash is left to Telegram), BackButton, scroll restore |
| `resource.ts` | `useResource` (loading, error, retry) and `useAction` (no double send) |
| `i18n.tsx`, `langs.ts`, `format.ts`, `copy.ts` | JSON dictionaries, Latin digits, dates |
| `ui.tsx`, `miniapp.css` | buttons, cards, rows, ring, tab bar, states |

Import `tokens.css` and `base.css` of the kit before `miniapp.css`.
