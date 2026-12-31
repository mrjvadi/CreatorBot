# Bot texts, buttons and the live demo (owner's request, 2026-12-22)

Applies to **every** bot we write. One Go package (`products/kit/bottext`) and one web module
(`products/webkit/src/bottext`); a product only declares its texts and screens.

## What the owner asked
1. Every value a bot can put in a text (user name, balance, ...) is listed in the panel next to the text.
2. The default texts are written better.
3. The page always shows the text in force right now, with its buttons.
4. Beside the editor there is a working demo that looks and behaves like Telegram; editing starts from it.
5. No security hole or bot failure can come from these texts, from the owner's side or a user's side.

## Declaration (Go, per product)
- `Var{Name, Label, Sample, Kind}`: `{balance}` + Persian label + realistic sample. Kinds: text, money,
  number, date, code. Values are strings the product computes; a Var can never name a struct field,
  setting or method. Tokens, keys, panel addresses and credentials, and other users' data are never Vars.
- `Text{Key, Group, Title, When, Default, Vars, Required, Max}`: `When` says when the bot sends it.
  `Required` are Vars that must stay (amount and card number in a payment text, the link in a delivery).
- `Button{Key, Default, To}` and `Screen{ID, Text, Rows}`: what is under a message and where a press leads.
  The bot builds its real keyboards from the same declaration, so the demo cannot drift; where a screen is
  dynamic (a product list) the declaration has sample rows, and a test compares it with the real screen.
- Global Vars in every text sent to a user: `{first_name}`, `{username}`, `{user_id}`, `{bot_name}`,
  `{date}`, `{time}`; products add theirs (`{balance}`, ...). `{{service.key}}` keeps working.

## Rendering (one path, used by bot and demo)
owner text → strict parser → tree → fill → Telegram HTML. Never string replacement on the result.
- **One pass.** A filled value is a leaf and is never scanned again. (Found 2026-12-22:
  `uploader/internal/bot/deliver_msgs.go` fillKV, `uploader/internal/upload/service.go` Render and
  `guardian/internal/texts` use chained ReplaceAll, so a value containing `{other}` is expanded.)
- Every value is escaped, capped (default 256 characters), and loses control characters, bidi controls
  (U+202A–202E, U+2066–2069, U+200E/F, U+061C) and zero-width characters, except ZWNJ (Persian needs it)
  and ZWJ inside emoji. Applies to values from users; owner text keeps ZWNJ/ZWJ and loses the rest.
- Text that renders empty, too long, or is refused by Telegram (400) falls back to the default text of that
  key, once, and the owner sees it in the panel. A broken text can never silence the bot or stop a sale.

## What an owner may write
Bold, italic, underline, strikethrough, spoiler, code, pre, quote, link. Anything else is shown as typed.
- The parser builds the tree itself with a depth limit (8) and a size limit (16 KB); stored form is the
  re-serialised tree, not the raw input. Limits are Telegram's: 4096 (message), 1024 (caption) after
  entity parsing, counted in UTF-16 units with the longest allowed values.
- Links: `https://` and `https://t.me/` only. No `javascript:`, `data:`, `tg://`, credentials in the URL,
  or placeholder inside an address. The panel shows the real host beside the link text.
- Button labels: one line, 1–32 characters, no duplicates in one keyboard, not starting with `/`.
  An owner changes the label and visibility only; the action (callback data) is always the server's.
  Buttons a flow cannot work without (pay, back) cannot be hidden.
- Unknown `{word}` is an error with a "did you mean" hint; `{{`/`}}` rules of `platform-sdk-go/textkeys` stay.

## API (`/api/texts`)
`GET` everything (declaration + value in force + version), `PUT` changed keys, `DELETE /{key}` default,
`POST /preview` drafts → trees and keyboards with sample values, `GET /{key}/history`, restore.
- Permission `settings` for reading and writing; writes in the audit log with old and new text; the last 20
  versions are kept. `PUT` carries the version read; a newer one in between answers 409.
- Body 64 KB, 60 previews and 20 writes per minute per admin. Unknown keys refused. Errors never echo SQL
  or internals. Row security per instance as everywhere.
- Preview never touches Telegram, a real user, a payment, or a panel. Only `Sample` values.

## Page
Desktop: list of screens and texts · editor · phone (sticky). Mobile: editor and demo as two tabs.
- The phone is a chat: `/start` answers with the current welcome, buttons lead to the next screen, back works,
  typing indicator, light/dark, restart. A banner says it is a demo.
- Press any bubble or button in the phone (edit mode) → its editor opens. Unsaved text shows at once.
- Editor: toolbar for the allowed styles, chips with Persian names that insert the value at the cursor,
  counter, default text, reset, history. Inserted values are visible as chips, not raw braces, where possible.
- "Try with": normal user, long name, name with symbols, no username, zero balance.
- The tree is drawn as React elements. `dangerouslySetInnerHTML` is forbidden (lint rule). Links in the demo
  do not navigate; they show the address.

## Threats and tests (each has a test)
| Threat | Defence |
|---|---|
| Template injection, reading secrets | no engine, no expressions; allow-list of string values |
| User named `{balance}`, `{{currency.x}}`, `<b>`, `</a>`, `&` | single pass, escaping |
| Stored XSS in panel or demo | tree → React elements; CSP on the panel as second line |
| Phishing link, `javascript:`, hidden host | https only, host shown, no placeholder in address |
| Text spoofing with bidi/zero-width | stripped from values and owner text |
| Bot falls silent (400 "can't parse entities", too long) | strict parser, limits, fallback to default |
| CPU/memory abuse | linear parser, size/depth limits, rate limits; Go fuzz test of parser and renderer |
| Forged callback from a changed button | action is never editable |
| Another admin/instance edits | permission, audit, version check, row security |
| Removing the amount or card from a payment text | `Required` |

## Steps
T1 kit/bottext + fuzz · T2 webkit/bottext + demo · T3 vpn (all customer texts, buttons, better defaults;
name, balance, service, volume, days, link) · T4 uploader (keeps existing overrides, fixes chained replace)
· T5 guardian, member, promo · T6 CSP for the panel hub (report-only first) · shop starts with it.

## Sources
- OWASP SSTI prevention (values only as data, minimal context, least powerful engine, roles + audit,
  output untrusted): https://cheatsheetseries.owasp.org/cheatsheets/Server_Side_Template_Injection_Prevention_Cheat_Sheet.html
- Telegram formatting and limits: https://core.telegram.org/bots/api/formatting.md , https://core.telegram.org/bots/api
- React raw HTML and `javascript:` links: https://dev.to/rahulxsingh/dangerouslysetinnerhtml-in-react-safe-html-guide-ole
- Bidi spoofing: https://attack.mitre.org/techniques/T1036/002/ , https://textslashplain.com/2025/02/21/guidelines-for-secure-filename-display/
