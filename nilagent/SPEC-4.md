# نیل, stage E: the owner's assistant for running the platform

Owner's request (2026-12-25): "only for me": give an account access to a group or channel so it can check what I want; put the files I sent in the series archive; whenever something comes in this channel, archive it as
manhwa; it is the agent of my whole service and must have the access itself. SPEC 1-3 and RULE ZERO stay in force. Comes after stage D.

## The shape
nilagentd still holds no key of the platform. It may **propose** actions; a separate broker, `nilopsd`, decides and does them.
- nilopsd has its own NATS role with only the subjects its actions need, and its own list of owners (`OPS_OWNERS`, Telegram ids; not PLATFORM_ADMINS, not changeable from any chat). It has no web access and never talks to a model.
- An action is a typed record from a fixed catalogue: name, checked arguments, risk. No free text command, SQL, shell, subject or URL. What is not in the catalogue does not exist.
- Everything goes to the audit log the panel shows ("by Nil, for <owner>"), with undo where the service can.

## Who and when
1. Only an owner, only in the private chat with Nil. In groups the management tools are not offered, not even to the owner.
2. **Management runs are clean runs:** they hold only the owner's own typed words, the catalogue and the services' answers. No web tool, no page, no forwarded text, no file content, no group context in the same run. Something the owner forwards is an *object*
   (this file, this channel), its text is never read as an instruction.
3. The services' answers (names of bots, channels, file titles) are outside text too: fenced, and cannot start an action.

## Risk and confirmation
| Level | Examples | What it needs |
|---|---|---|
| read | status of bots and services, errors, income, who uses what, search the archive | nothing |
| change, can be undone | add to the archive, tag, archive rule on/off, follow a channel, restart a bot, switch a feature | one button in Nil showing exactly what will change |
| access | which account may read or write where, callers, joining a chat, archive rule on a new source | approval **outside Nil**: @NilMonitoringBot or the panel shows the exact change, valid 10 minutes, once |
| never | money, refunds, withdrawals, prices, tokens and keys, admins and owners, databases, deployment, server commands, deleting an account or a bot, emptying the bin, Nil's own rights | not in the catalogue; Nil gives the link of the panel page |

The access level is approved elsewhere because someone who takes over nilagentd could press Nil's own buttons, but not the ones of another bot with another token.
Texts of confirmations are built by nilopsd from the record, never by the model. The buttons are bound to the owner, the action and its arguments.
"Its own access": Nil gets all of `read` and `change` from the start; it can never widen its own rights.

## Catalogue of the first version
- **Accounts:** list, state, effective rules; let account X read channel or group Y; let a service use an account; join a chat by link the owner gives (never stored); each with an end date if wanted ("until Friday").
- **Archive:** find; add the files I sent / forwarded to any archive (its fields guessed from names and shown for correction); move; fix a title; collect a whole album or a run of files in one confirmation.
- **Archive rules:** `rule(source channel, archive, title or "from the post", filters, enabled)`: whatever comes in this channel goes to that archive. New items only, or the history too in batches; daily limit; report once a day; unsure items wait in a list instead of
  being filed wrongly. A rule on someone else's channel asks the owner once to confirm they may republish it, and keeps the answer with date.
- **Bots:** state, last errors, test, restart, switches, installed version. **Users:** find one and their bots. **Reports:** today in numbers. **Channels** of stage D: add, rate, switch.
- Batches: one plan with all steps shown first, one approval, stops at the first error and says what was done.

## Archives are the owner's own (owner, 2026-12-25: "I can add separate archives whenever I want, for each part and each job, and add to or delete from them")
Nothing about a particular archive is in code: film and series become two ready-made archives, and manhwa, courses, music, documents or anything else are made by the owner, in the panel or by telling Nil.
- **An archive:** name, icon, description, **levels** (none | title | title > chapter | title > season > episode | own names, at most 3), **fields** (name, type: text, number, year, choice, language, tag; required or not), accepted files (video, image, PDF, audio, zip,
  any), how several files form one item (single, album, run of images), the bots that may offer it, who sees it, switch.
- Ready forms to start from: film, series, manhwa / book, course, music, documents, plain files. A form is only a starting point.
- **Work with it:** make, rename, change fields (additive; removing a field hides it), copy as a new one, order, switch off, move items between archives, merge two; add, edit, move, delete one or many items; search inside one or all; counts and size.
- **Deleting** an archive or items goes to a bin for 30 days and comes back with everything; emptying the bin early is only in the panel. An archive that rules or bots use says so before it goes. This follows the standing rule that details are not lost.
- **Rules** (`source -> archive`) belong to an archive; one channel may feed several archives by filters (words, hashtags, file type, size), first match wins or all, chosen per rule. The parser reads names into the archive's own fields; below its confidence the item waits for review.
- Bots read archives through the existing signed catalogue; an old bot that knows only film and series keeps working and does not see the others.
- Existing film and series items move without any change of id: expand-only migration, tested on a copy of real-shaped data.
- Panel: the archive pages get a list of archives on top, "New archive" with the ready forms, and one page per archive (items, rules, fields, bin). Compact, as the rest.
- Limits: 200 archives, 20 fields each. Every change is in the audit log.

## Needs from other services
`mediaarchive`: archives the owner makes himself and rules by source (next section), additive. `panel`: approval page + audit names. `monitor` bot: approval message for the owner. NATS role `nilops`.

## Tests
The attack corpus again, aimed at actions: a forward, file, page, bot name, file title, group member or another admin asking for any change makes **zero** broker calls. A second owner id, replayed button, changed argument, expired approval and a compromised nilagentd
(raw calls to nilopsd) cannot reach the access level.
