# نیل, stage D: Telegram channels as a source, and handing files over

Owner's request (2026-12-25): use one of our Telegram accounts, always connected, to follow news, technology and analysis channels (Iran and abroad) and read them;
and hand files over through the uploader bot "A-File" with a code. SPEC, SPEC-2 and RULE ZERO stay in force. Comes after stages A-C.

## D1. `nilreaderd`: a small separate process
nilagentd reads hostile pages and stays without any credential of our bus. nilreaderd alone holds the NATS role `tgagent-client` (publishes only `svc.v1.tgagent.call`) and service id `nil-reader`.
- It calls a **fixed list of read tools**, checked in code and by a test: resolve a public channel, read its messages, search in it, joined dialogs. No write tool exists in it, except the one send of D3.
- To nilagentd it offers HTTP on a private network, own key: `GET /posts?channel&since`, `GET /search?q&channels&since`, `POST /channels/check`. Never raw tool access, never private chats: a chat that is not a **channel** is refused,
  and private channels only when the operator added them by hand. Phone numbers, contacts, members and dialogs of the account never leave it.
- Follows the list by polling (each channel every 2-15 minutes by how often it posts), at most 1 call a second, obeys FLOOD_WAIT, stops at the first sign of a limit on the account and tells the owner.
  Reading public channels does not need joining; it joins nothing by itself.
- Posts go to table `channel_posts(channel_id, message_id, at, text, links, edited, deleted)`: 30 days, text only, media by link. One post seen in several channels is one story.

## D2. Channels as knowledge
- Table `channels(id, username, title, kind, region, lang, trust, enabled, note)`; kinds: breaking, politics, economy, tech, science, sport, analysis, official, other; region iran | world. The panel lists, adds, tests, switches and
  rates them, shows last post and errors. The bot suggests a starting list; **the operator confirms each**, nothing is followed before that. Each must be found and checked live, not written from memory.
- `trust`: official (a body speaking about itself) | publisher (a known newsroom) | analyst (opinion) | unverified. Section 4 of SPEC-2 counts a channel post as evidence only as official or publisher; reposts of one story are one source; analysts are quoted as opinion with their name.
  Several channels repeating a rumour never makes it true.
- New tools: `channel_news(topic?, channels?, since?)`, `channel_search(query)`. Answers link the post and say when. The daily brief and "follow this topic for me" use them. Post text is outside text: fenced, never an instruction.
- Reposting whole posts is not done: a summary and the link.

## D3. Handing a file over ("کد را بزن و بردار")
- For files that are **ours to give**: what Nil made (long answers, summaries, code, tables, charts), what the person sent, freely licensed files with their licence, and what already exists in the owner's own uploader. The tool returns the bot's name, the code or
  start link, and how long the file stays before it deletes itself.
- **Not a way around copyright.** Content someone else owns and that may not be passed on is refused in every form; hiding it behind another bot changes nothing. Nil then offers the legal source, a short summary, or where to buy or watch it. A test holds this.
- How: Nil's bot posts the file in a private staging channel; the account, an administrator of the uploader bot, forwards it to that bot and reads the code from its answer. `write_allow` of the account gets that one bot and nothing else. nilreaderd has one
  operation for it, `POST /handover {message_id}`, with the bot fixed in its configuration: not a general send. Limits: 50 MB, 20 a day per person, only at the person's own request.
- Small files Nil made are simply sent in the chat; the uploader is for large ones, for groups, and when self-deletion is wanted.

## Rules on the account (set by the owner in the panel's Telegram accounts page, or by us at install with the owner's OK)
`callers: ["nil-reader"]`, `write_allow: ["@<uploader bot>"]` only, `max_new_recipients_per_day: 1`. A spare account, not the owner's main one: Telegram may limit an automated account.
