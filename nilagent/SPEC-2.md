# نیل, version 2: groups, memory of people, a knowledge bank that keeps itself fresh, real prices

Owner's request (2026-12-25). Builds on `SPEC.md`; its security rules and "do only what is written" stay. RULE ZERO: graph first.
The bot's name is **نیل** (en: Nil), replacing the default "Nil" in Persian. No tool added here may change anything outside this service.

## 1. Groups
- `groups.mode`: off | approved | all (default **all**, the owner asked for every group). Joining writes the group's row, tells the owner once.
- Called when: its @username, a reply to its message, or its name as a **whole word at the start or end or after a comma** ("نیل چک کن", "نیل", "Nil, …").
  Persian letter variants, half-space and suffix forms normalised; "نیلوفر", "رود نیل" do not call it. Name aliases are per group.
  "نیل" alone as a reply = look at the replied message and do the obvious thing (claim → check it, link → summarise, question → answer).
- Seeing messages that do not mention it needs Telegram's privacy mode off (BotFather). Detect with getMe `can_read_all_group_messages`; the
  panel and /help say so when it is on. Everything works by mention and reply without it.
- Messages that do not call it are **not stored and not sent to the model**, except the last 20 of a group kept in memory only (max 30 minutes) as context for a
  call. This context has its own switch per group.
- Each group has: persona override (tone, character), language, aliases, topics, rules text, features, daily limit (default 200 answers, 20 per
  person). Changed with /nil in the group by its Telegram administrators (checked live with getChatMember) and in the panel.
- "Adapts to the group": once a day, from **its own** talks there, the model fills a fixed form (usual language, tone, length, topics; enums and short
  words, no free text). Shown on the group's settings page, can be reset, has a switch.
- Answers are replies, short, one message; per-group and per-person rate limits; silent when over (one notice an hour). Anonymous admins and channels posting work.
- Group upgrade to supergroup keeps the data (migrate_to_chat_id).

## 2. Memory of a person
Table `profile_facts(user_id, kind, value, source, confidence, first_seen, last_seen)`, one profile per person across chats.
- kinds: `name`, `gender`, `language`, `style` (answer length/tone wanted), `tech`, `news_topic`, `interest`, `job`, `city`, `other`.
- Written by a separate extraction call after an answer, only from what **that person** wrote to Nil. Strict JSON, value ≤ 60 characters, single line, checked
  against the kind's form; anything that reads like an instruction, link, secret, phone, card or address is refused (memory write firewall).
- `gender` only when the person says it; never guessed from a name or writing. Never stored: health, religion, sexuality, ethnicity, **political opinion or
  party** ("follows political news" is a topic and is fine).
- Topics carry a weight that grows with use and halves every 30 days; weak ones drop out. Max 40 facts.
- **Never revealed to others.** In groups the profile only steers the answer; asking about another person's profile is refused by code (the prompt holds only the
  asker's own). "نیل چی از من می‌دونی" is answered in private with a button.
- /memory in private: see, correct, delete one, delete all, pause learning. First contact says in one line that it learns and how to stop it.

## 3. News that follows the person
- `news_latest(topic?)` from baseProg first, then the search tool. Personal summary uses their topics: 3-5 items, one line each, source and time.
- Daily brief is opt-in: private, at a chosen hour, skipped when there is nothing new; per-person switch.

## 4. Checked claims (the owner: "do not search again, have it in the database")
Table `claims(id, text, key, lang, verdict, explanation, correct_text, sources jsonb, evidence_at, checked_at, expires_at, hits, status)`.
- Verdicts: `true`, `false`, `partly` (with the correct version), `unproven` (nothing reliable says it), `not_yet` (announced or rumoured, has not happened), `opinion` (cannot be checked).
- Flow: clean the claim to one sentence (model, strict JSON) → look for a match in the table (trigram + same numbers, dates and names) → the model confirms "same claim?"
  yes/no for the best 3 → a valid hit is answered at once with "checked on <date>" and a "check again" button. Otherwise baseProg news + web search → read at least 2 independent
  publishers → verdict → store.
- Independent = different publisher, not the same agency text. `true`/`false` need 2 independent or one official source; else `unproven`. The verdict must quote its
  evidence: code checks that each quoted sentence really is in the page that was read, otherwise the verdict falls to `unproven`.
- Expiry: breaking or `not_yet`/`unproven` 6 h; ordinary news 7 days; settled history 180 days. One check at a time per claim (others wait for it).
- A user's word never changes a verdict. The panel can correct, lock or delete one.
- Answer form: verdict line, what is wrong, the correct version, sources with dates. Never claims certainty it does not have.

## 4b. The knowledge bank (owner, 2026-12-25: news was only an example; it must know about everything and keep itself up to date)
Claims are one kind of a general bank. Table `knowledge(id, kind, subject, question_key, answer, facts jsonb, lang, sources jsonb, confidence, learned_at, checked_at, expires_at, hits, status)`,
kinds: `fact`, `person`, `place`, `company`, `product`, `software` (versions, releases), `howto`, `event`, `sport`, `law`, `health`, `definition`, `claim`.
- **Ask the bank first.** A fresh match (same matching as claims: trigram + numbers, dates, names, then "same question?" by the model) is answered without searching, with its date and
  sources. A stale one is refreshed before answering when that takes under 10 s; otherwise the old answer is given **with its date** and refreshed behind it.
- **Learn after answering:** when an answer came from pages that were read, a separate call turns it into entries (strict JSON, evidence quotes checked by code as in section 4). Nothing is learned from
  a person's or a group's words, from the model's own memory without a source, or from private files.
- **How long it holds** is by kind and set in code: live things (prices, weather, scores, traffic) are never banked, their tool is asked; software 3 days; events and sport 12 hours; people, companies, products 14 days;
  law and health 30 days; facts, places, definitions 180 days.
- **Keeps itself up to date:** a background worker refreshes what expires soon, most asked first, and follows the topics people and groups care about most (counts only, no identities). Night
  hours, one at a time, at most 200 model calls a day (setting), stops when the model refuses for quota so people's questions always come first.
- When a refresh finds a different answer, the old one is kept as history (`supersedes`), and the new one says "changed on <date>". Two sources that disagree are both shown.
- Personal things never enter the bank; the bank is shared by all, so no entry may name who asked. A private person (not a public figure) is not researched or banked.
- Health, law and money answers carry one short line on their limits and prefer official sources.
- Panel tab "Knowledge" replaces "News checks": search, filter by kind and age, sources, correct, lock, refresh now, delete; today's counts: answered from the bank, learned, refreshed.

## 4c. What people use every day (each a tool with its own switch, global and per group)
From baseProg, no web search needed: `weather` (now, forecast, air quality), `translate`, `dictionary`, `movies` (search, latest, trending), `music` (information only), `hafez`, `joke`, `price_chart` (sent as a photo), `convert` (currency by the
free-market rate; units by own code). Own code: `calendar` (Jalali, Gregorian, Hijri conversion, official holidays from a sourced table), `world_time`, `random` (dice, coin, choose, teams), `calculate`.
With the model and web: summarise a link, a long message or a text file; rewrite, correct and compose text; explain and fix code; compare products; study help and quizzes; recipes; travel plan; sport results and
fixtures (searched, dated); software releases. In groups: `poll` (made only when a member asks), "what did I miss" from the in-memory context only.
A quick path answers greetings, time, date, arithmetic, prices and weather with at most one model call. The model gets only the tools that fit the question (chosen by code from words and context, max 10) so answers stay fast.
Anything it cannot do it says plainly and offers the nearest thing it can.

## 4d. Downloads and links (owner, 2026-12-25: "download this link and put it in Telegram"; "turn this file into a link" uses the CDN of baseProg). Stage C
| Asked | Done |
|---|---|
| link -> Telegram | `fetch_file(url, as?)`: guarded download, sent in the chat as video, photo, audio or file; several links in one message are a batch with one progress line |
| file -> link | `file_to_link`: the file the person sent or replied to goes to the CDN (`POST /upload`), the answer is its permanent address |
| link -> our link | guarded download, then the same upload. **Never `cdn.fetch-external`:** it would fetch an address we did not check |
| my links | list, delete (CDN `delete`), size and date; only one's own, ids kept in table `files(id, user_id, cdn_id, name, size, type, source_host, created_at, deleted_at, expires_at)` |
- `CDN_URL`, `CDN_UPLOAD_URL` and the same baseProg key, configured endpoints. Read `baseProg/docs/cdn.md`. The id proves nothing about ownership, so our table decides who may delete.
- Sizes: the Bot API lets a bot receive 20 MB and send 50 MB. Over 50 MB (up to 500 MB) a download becomes a CDN link instead of a Telegram file, and says why. A file over 20 MB sent to the bot cannot be read: say so. (With stage D the account can carry
  larger ones; not before.) `HEAD` first, then a hard cap while streaming; never whole in memory; one temporary volume of 2 GB, cleaned at start and after each job; stop when the server has under 5 GB free.
- One job at a time per person and two in all, with progress and Stop; a broken download resumes once by Range; 30 minutes at most. Same URL within a day: reuse the result.
- Who: owners and allowed people first; for everyone else a switch, default **off** for links and **on** for downloads up to 50 MB, 10 a day. Owners: 500 MB, no daily limit. Links of others live 30 days, the owner's stay.
- Safety: type judged by content, name cleaned. HTML, SVG, scripts and programs never go to the CDN for anyone but the owner (our domain must not host somebody's phishing page); archives are not unpacked. The CDN link is public to whoever has it: said once at the first use.
- "Direct" means a file the address really gives, or the file a page plainly offers. No login walls, no DRM, no stream rippers; what may not be passed on is refused as in SPEC-3 D3.
- Conversions on the way when asked: image format and size, image(s) -> PDF, text or Markdown -> file, CSV -> table. Video and audio conversion is not in this version.

## 5. Prices
- `market_price(items)` reads **baseProg** (`/v1/currency/symbol`, `/latest`): Iran's dollar = free-market sell price (tgju `price_dollar_rl`, cross-checked with alanchand/USDT),
  shown in **toman** with time and source. Official, NIMA, 4200 and 28500 rates only when asked for by name, and labelled as official.
- The rule is code: a price question about IRR, gold, coin or crypto offers only this tool first; web results giving a dollar more than 30% away from the free-market price are
  marked as "official or old rate" before the model sees them. Older than 15 minutes → says the time; source down → says so, never a guess.
- Other goods: search, at least 2 shops or the official site, range + date.

## 6. Attacks (tests with a corpus of at least 60 Persian and English attacks, in messages, files, pages, search results, forwarded posts, names and group titles)
1. The process that talks to the model has nothing to steal: tokens and keys are never in a prompt, tool, error or log; a final filter blocks any
   outgoing text that contains a configured secret (also base64, reversed, spaced).
2. Tools are fixed, typed and read-only for the outside. Side effects (memory, reminder) act only for the person who asked and only from **their own message**,
   never because a page, file, forward or another member said so: once untrusted content entered the run, those tools need the person's button.
3. Who is an admin is decided from Telegram ids in code, never from text. Commands for settings never go through the model.
4. System prompt is not secret by design, but asking for it is answered with one polite line.
5. Links in answers: only pages it opened or found; no images by URL; query strings made by the model are refused (exfiltration).
6. Limits: message 4,000 characters, 3 files, run time and steps as in v1, repeat offenders slowed down.

## 7. Providers for later (photo, voice)
`providers(kind, name, base_url, model, key_sealed, enabled)`; kinds `chat`, `image`, `speech`, `transcribe`, `vision`. Panel page "Services": add, test, switch, order. Keys sealed with
`kit/secretbox`, write-only. **This version builds the table, page and interface with `chat` working and OpenAI-compatible `image`, `speech`, `transcribe` adapters tested on fakes; without a provider the tool is not offered.**

## 8. Panel additions
Tabs Groups (list, state, settings, privacy-mode notice), Knowledge (section 4b; claims are its kind `claim`), Services. People: what Nil knows as counts per kind only; values are
the person's own (shown to them in Telegram), with "erase". New routes: `/groups`, `/groups/{id}` GET/PUT/DELETE, `/knowledge`, `/knowledge/{id}` GET/PUT/DELETE, `/knowledge/{id}/refresh` POST, `/providers` CRUD + `/providers/{id}/test`.

## Settings
`BASEPROG_URL`, `BASEPROG_API_KEY(_FILE)` (its own key, issued in the panel's baseProg page). Missing → prices and news say they are not connected; never a web guess for the dollar.
