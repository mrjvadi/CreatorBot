# webkit: the shared source of the product panels

One folder, imported by every product panel (guardian, uploader, and the next
ones). No npm package: each app reaches it through the alias `@kit/*` →
`../../webkit/src/*` (Vite alias + tsconfig paths). React, lucide-react and
vazirmatn always come from the app's own `node_modules`.

## What is here (`src/`)

| Import | Gives you |
|---|---|
| `@kit/emoji` | انتخابگر ایموجی پرمیوم (ذخیره‌شده، جست‌وجو، لینک)؛ `products/kit/emojilib` |
| `@kit/bottext/*` | the rich text editor (`TextEditor embedded`), the keyboard (`keyboard/KeyGrid`, `ColourField`, `IconField`), the chat preview (`phone/`) and `rich/entities` (source ↔ Telegram entities) |
| `@kit/boot` | `mount(App)`; loads fonts, tokens, base, shell, components and chart CSS in cascade order |
| `@kit/app` | `createApp(config)` → `{ App, useMe }`: providers, `/api/me`, shell, route to page |
| `@kit/api` | `createApi({ codes, showServerText, fallback })` → `{ call }`, `ApiError` |
| `@kit/routes` | `createRoutes(import.meta.glob(...))`, `PageRoute<Perms, Group>` |
| `@kit/alerts` | `usePolledSnapshot(subject, empty, collect)` for the alert centre |
| `@kit/shell` | `AppShell` (sidebar, top bar, palette, alerts, tabs, drawer) and its types |
| `@kit/ui` | Theme, Toast, Notice/Alert, Skeleton, Empty, Field, Switch, StatTile, PageHead, Tabs, Chip, CopyButton, downloadCsv, Confirm, Prompt, DateTimeField, and the shadcn-style card primitives: Card/CardHeader/CardTitle/CardDescription/CardContent/CardFooter/CardAction, CardGrid, Button, Badge, Input, Separator, DetailList/DetailRow |
| `@kit/chart` | AreaChart, Bars, Donut, Progress, Spark |
| `@kit/lib` | `useRoute`, `Link`, `navigate`, `useLoad`, `describe`, `rich`, `n`, `when`, `faSafe`, `reasonText` |
| `@kit/i18n` | `I18nProvider`, `useT`, `LangSwitch`; merges `src/i18n/*.ts` of the kit and of the app |
| `@kit/admins` | `AdminsPage`: the admins of a bot over the routes of `kit/admins` (Go). Give it `me`, a `source` with the product's calls, the permission list and what a new admin starts with; `mode="draft"` saves with a button, `flags` adds switches such as «view only», `ids` formats Telegram numbers. The sentences stay in the app's dictionary |
| `@kit/memberbot` | `MemberBots` (the paired ممبر bots of this bot: list, how to connect, disconnect) and `MemberChannels` (the lock picker's «کانال‌های ممبر» group); both take the app's `call` |
| `@kit/broadcast` | `BroadcastPage`: composer (kinds, audiences, preview, button, pin, auto-delete), draft card, history with pause, resume, stop, delete. Give it a `source` with the product's calls; `kit/broadcast` `Panel` serves them as they are |
| `@kit/payments` | `MethodsPage`, `PaymentsPage`, `DepositsPage` over `products/kit/payments/API.md` (see «Payment pages») |
| `@kit/dayChart`, `@kit/jalali` | per-day bar chart, Jalali calendar maths |
| `@kit/bottext` | `BotTexts` (give it the app's `call`): texts and buttons editor with the demo phone, over `/api/texts` of `products/kit/bottext`. Try it with `dev/bottext` |

`src/miniapp/` holds what a bot's customer web app (Telegram Mini App) is made of; see its README. It does not use the panel modules above.

Also: `vite.shared.ts` (shared Vite config), `check-i18n.mjs` (duplicate-key check over kit + app dictionaries), `template/` (a panel skeleton).

Left out on purpose: the plain Texts page (the texts editor is `@kit/bottext`).

## Payment pages

For a product that mounts `payhttp.Admin` under `/api/pay`. Harness with a mock server: `dev/payments`.

1. Give the pages what the admin may do: `const perms = { view: boolean, review: boolean, manage: boolean }` from the product's `me`
   (vpn: view = can_payments || can_settings, review = can_payments, manage = can_settings). The server checks again.
2. Routes:

```tsx
import { DepositsPage, MethodsPage, PaymentsPage } from '@kit/payments'
// '/payment-methods' and the route of one method: match: /^\/payment-methods\/([a-z0-9_]+)$/
<MethodsPage call={call} perms={perms} />
<MethodsPage call={call} perms={perms} kind={params[0]} />
<PaymentsPage call={call} perms={perms} receiptSrc={(p) => `api/pay-receipts/${p.id}`} />
<DepositsPage call={call} perms={perms} />
```

- `receiptSrc` is the product's own route that serves the Telegram file `receipt_file_id` behind the panel gate;
  without it the page says the picture is in the admins' bot message.
- Optional: `base` (API mount, default `api/pay`), and on `MethodsPage` `path` (default `/payment-methods`),
  `featuresPath` (default `/features`), `currency` of the bot's prices (default `IRT`).
- `call` sends `Accept-Language`, so `Admin.Text` should answer in that language: field labels, reasons and
  method names come from the server.

## Starting a new panel

1. `cp -r products/webkit/template products/<name>/web`
2. In it, rename `package.json` "name"; set `<title>` in `index.html`; set `name`, `brandIcon`, `storageKey` in `src/App.tsx`; set the API port in `vite.config.ts` (`apiPort`).
3. `npm install`, then edit `src/api.ts` (types and calls), `src/alerts.ts`, and add pages as `src/pages/<x>/route.tsx` + page file. Persian sentences go in `src/i18n/*.ts`.
4. `npm run build` writes to `products/<name>/internal/web/dist` (embedded by the Go server).

Files a panel must own: `package.json`, `vite.config.ts`, `tsconfig.json`, `index.html`, `check-i18n.mjs`, `src/{main.tsx, App.tsx, api.ts, routes.ts, alerts.ts, app.css, vite-env.d.ts}`, `src/i18n/*.ts`, `src/pages/*`.

The Docker web build stage must copy `products/webkit/` next to `products/<name>/web/` (the relative path `../../webkit` must exist).

## Card layout (every panel)

Most things a panel shows are large, spacious cards side by side, like the
main panel. Put items in `CardGrid` (phone 1 column, tablet 2, desktop 3,
wide 4; `cols={2}` caps at two) and each item in a `Card`; label/value pairs
go in `DetailList`/`DetailRow`. The shared lists (`.list`, `.pay-list`,
`.tiles`, `.bc-list`, code rows, switch rows) already render as card grids
through `src/styles/cards.css`, loaded by `boot` after `components.css`, so
existing pages change without new markup. Text wraps: nothing is cut off
with an ellipsis. Motion is CSS (card entrance stagger, hover lift,
ViewTransition keyframes) on purpose: the kit is imported by alias, so a
motion package would have to be installed by every consumer panel and added
to `vite.shared.ts` SHARED_PACKAGES before the kit could import it.
