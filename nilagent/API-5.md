# nilagent panel API, version 5

Everything in `API-4.md` stays unless changed here. Same base `/api`, identity and error shape.

## New setting (GET, PUT /settings)

An omitted field keeps the stored value.

| Field | Default | Meaning |
|---|---|---|
| `features.management` | **false** | An owner may read and change the platform by asking Nil in private (SPEC-4, stage E1) |

It is platform-wide only: it is not a group switch and management never happens in a group.

Turning it on is not enough by itself. It works only where `nilopsd` is installed and `OPS_OWNERS`
names the owner; the panel cannot read or change that list.

## For the panel (not built yet)

* A switch labelled «مدیریت پلتفرم», off, with the note: only the ids in `OPS_OWNERS`, only in their
  private chat; money, tokens, admins and deletion are never done from a chat.
* Audit log: a restart done this way appears twice, as creator's `bot.restart` (with `by: nilops`)
  and as `nil.bot.restart` with `after: {"by": "Nil", "for": "user:<id>", "done": true}`. A label for
  `nil.bot.restart` («ری‌استارت با نیل») belongs in `auditLabels.ts`.
