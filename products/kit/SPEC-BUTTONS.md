# Buttons editor (owner request, 2026-12-24)

Owner's words: buttons cannot be edited or moved; they must be removable and
addable; buttons must not live inside the text part but in their own part
**under** it, where a button is added and **dropped where it is needed**.

## Today
`kit/bottext`: a screen's rows are declared by the product. An owner may only
rename a button or hide it, and most buttons are `Fixed`, so in practice nothing
can be changed. `ScreenButtons` lists buttons as chips; there is no order.

## What the owner gets
The card draws rows left to right in both panel languages, because that is how
Telegram and the phone preview draw them (decided at review, 2026-12-24).
Under the text of a message, a card "Buttons" that looks like the real keyboard:
- **Move**: drag a button within a row, to another row, or between rows (makes a
  new row). Mouse, touch (hold, so the page still scrolls) and keyboard. Every
  move is also possible without dragging, from the button's menu (up, down,
  start side, end side) (WCAG 2.2 SC 2.5.7).
- **Edit**: a press opens the editor right there: label, colour, and for the
  owner's own buttons what it does.
- **Remove**: takes it off this screen. A product button goes to the shelf
  "Removed buttons" and can be dragged or tapped back. An owner's button asks,
  then is archived (never erased from history).
- **Add**: "+ Button" makes one of three kinds, then it can be dropped in place:
  1. open an https/tg link; 2. open a screen of the bot that needs no
  parameters; 3. send a message the owner writes (same strict parser, same
  values, preview and checks as every text).
- "Back to the default layout", history, one save bar for the whole page, and
  the phone preview showing the draft at once.

## Rules
- Locked = only what the flow cannot work without: pay/confirm/cancel, the join
  check, back. Locked buttons can be moved and renamed, not removed; the lock is
  shown with its reason. Review every `Fixed: true` in all five products:
  menu entries are NOT locked, removing one warns about what users lose.
- A removed or moved button keeps working if an old message is pressed.
- Buttons switched off by a feature switch are shown dimmed with the reason, keep
  their place, and are not sent.
- Dynamic rows (`Data`: products, locations) move only as one block.
- An action is never taken from the browser: product buttons are named by key
  and the product gives the callback, as now (`Book.Inline`). Owner buttons are
  sent as `cb:<id>` and looked up within the instance. Links pass the existing
  link check. Screen targets come from a list the product declares.
- A product update that adds a button to a screen the owner arranged: the new
  button appears (end of the keyboard, before back), never lost. A layout naming
  a button that no longer exists skips it. An unreadable layout falls back to the
  declared one and is recorded like a failed text.
- Telegram limits checked on the server: row width (8 inline, 12 reply), total
  count, callback_data 64 bytes, label rules, no duplicate labels in a reply
  keyboard, at least one button in a reply keyboard.
- Layout is common to all languages; labels stay per language.
- Same optimistic `version` as the texts; one save is one transaction for texts,
  labels, layouts and own buttons.
- Feature switch "own buttons" (owner's permanent rule), off = own buttons are
  not sent; layout stays.
- Written once in `products/kit` and `products/webkit`; products only declare.
- Migrations are expand-only, forced RLS, with the instance in every key. An old
  version beside the new schema keeps working.

## The platform's own bots (2026-12-27)

wallet, creator, ads and Nil have the same editor for buttons only. `botbuttons` holds the declaration, the applier for a bot without a database and the coverage recorder. wallet/creator/ads send the declaration with their configuration request and platformbots keeps the arrangement; Nil keeps its own.
