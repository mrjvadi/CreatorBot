# SPEC-8: short answers, and one answer for everybody while it holds

Owner, 2026-12-25: the texts are bad; make them very short and very good; details only
when somebody wants them. A question answered once (a dollar price, a piece of news) is
answered from memory while it holds; the model itself says how long and gives keywords;
a slightly changed wording of the same news must be recognised. Fewer model requests is
the goal. Use Telegram's newer features (buttons, premium emoji).

What was wrong in real answers: 500-1100 characters for a simple question; a fold in
every answer with filler in it; hedging and advice nobody asked for; the same news
checked three times; "is there anything I can help with" after a greeting; a price
answer rewritten by the model with a wrong word in it; "tell me the dollar in an hour"
answered now.

## 1. The answer
- Visible part: the point in the first line, 1 to 3 short lines, about 300 characters at
  most (a price: one line per item; a list the person asked for, code and a text they
  asked to have written are free of this). No preface, no repetition of the question,
  no closing offer, no advice that was not asked for, at most one short caution and
  only when it changes what the person would do.
- Everything else goes in one part that is not shown: `:::more`. The bot stores it and
  puts a button «توضیح بیشتر» under the answer. Pressing it opens the stored part in the
  same message (and «کوتاه» closes it). No model request. When there is nothing worth
  adding there is no `more` and no button.
- `:::fold` is no longer offered to the model (still parsed for old text).
- Code keeps the limit, not trust: an answer over it is cut at a paragraph end and the
  rest moves to `more`. Never cut inside a table, code, bold or a list item. No second
  model request to shorten.
- A person's or group's standing request for long answers still wins.
- Tone: spoken, natural Persian as a sharp friend types. Rewrite agent/style.md with a
  few before/after pairs taken from the faults above (invented subjects, no real user
  text). Keep the prompt within the budgets of budget_test.go.
- Latin digits in everything sent, also when the model writes Persian ones.

## 2. One answer for everybody while it holds
- In the SAME model answer (no extra request) the model ends with one line
  `:::keep {"minutes":120,"kind":"news","topic":"...","keywords":["..."]}` or leaves it
  out. Code strips it always, also when it is broken or half streamed; it must never be
  seen by a person.
- Only a question that stands alone, speaks of nobody in particular and is no private
  matter may be kept. For such a question the run is made WITHOUT the person's facts,
  memories, history, name and standing content, so that nothing private can be in a
  shared answer (and the prompt is smaller). A question that needs the talk is answered
  as today and never kept. Prove it with a test that plants private facts.
- Validity: the model proposes, code bounds by kind: price 5 min (fixed), weather 60 min,
  news 15 min to 12 h, schedule or announcement until the day it speaks of ends, sport
  5 min to 12 h, claim as the bank does, stable fact up to 90 days. "Not known yet" and
  a failed search are kept 10 min at most. An answer written by the model without
  reading a page may be kept only as a stable fact.
- Lookup before the model, by code:
  1. the same key;
  2. keywords, names, numbers, dates and negation compared, weighted so that rare words
     count most. High: reuse. A different number, date, place, name or negation: never.
  3. in between: one tiny request holding only the question and up to 3 candidate
     topics (reuse bank's `same`), and the wording is remembered under the entry so that
     it is asked once.
  4. below: a new run.
- News that somebody forwards, quotes or replies to ("is this true?", "what is this?")
  is looked up by the news text itself, not by the question. The same news from another
  channel with changed words must hit; the same story with a new number or a new
  development must not, but the earlier answer and its pages are given to the run so it
  need not search from nothing, and the new answer supersedes the old one.
- Relative words ("tomorrow", "today", "now") are resolved to a date in the key.
- Several people asking at once wait for one run.
- An answer from memory is the stored text. Under it, small: when it was checked
  («بررسی 14:20») only for things that change, and a button «تازه کن» that runs anew
  (once per entry in 5 minutes for everybody; otherwise it says how fresh it is).
- "Wrong" / «درست نیست» in reply drops the entry and asks anew, as today.
- This joins `learned` and `bank`; do not build a third store beside them. Say in the
  report which of the two holds what, and remove what becomes double.
- Panel/API: these entries appear in the lists that exist, with topic, keywords, valid
  until, hits; edit, delete and lock work. Counters: answered without a model request.

## 3. Prices
A plain price question is written by code from the source, never by the model: one line
per item, icon, bold number, unit, and the time. The value is reused for 5 minutes.
«تازه کن» obeys the 5 minutes. Questions that need thinking ("should I buy") go to the
model.
"Tell me the dollar in an hour", "every morning at 9 send me the price of gold": a
reminder that carries a live lookup (market_price, weather); at its time code fetches and
writes it, without the model. Same limits as reminders.

## 4. Telegram
- Buttons, two per row when short, one when long, only those that do something here:
  «توضیح بیشتر», «تازه کن», «منابع» (sources open in the message, no longer a list at
  the end), copy button for a code, address or number worth copying, and at most ONE
  short follow-up question the model proposes in `:::keep` ("next") when it is truly
  likely, none under an answer that is not known yet; pressing one asks it (and is looked up in memory first). In groups at most
  one row. Who may press: «توضیح بیشتر» and «منابع» anybody; follow-ups count on the one who
  presses.
- Buttons still work after a restart and after days: what they open is in the database
  (expand-only migration), pruned after 30 days with a friendly line then.
- Premium emoji: wire botkit/emoji's writer as the platform bots do (the pack `nilteam`,
  only icons that have an id, plain emoji as fallback, no upload). Code chooses one icon
  by kind of answer (price, news, weather, reminder, checked true/false, warning) and
  for buttons; the model still puts no emoji in running text. At most one icon a message
  besides buttons.
- Rich messages stay for tables and code; a short answer is a plain message.
- Look up the current Bot API documentation for what buttons, rich text, reactions and
  message effects offer now, use what makes the answer shorter or clearer, and list in
  the report with links what was used and what was left out and why.

## 5. Switches (every feature has one, platform and group): `more_button`,
`shared_answers`, `refresh_button`, `followups`, `premium_emoji`.

## 6. Proof
- Table test of at least 40 pairs for the lookup, half of them must NOT match (another
  date, number, city, person, negation, team, older development), Persian and English.
- No private data in a shared entry; no `:::` marker ever sent, with broken and streamed
  input; buttons after a restart; ten people at once make one run.
- A live test like TestLiveMemory for 15 questions: length of every visible part,
  requests used in round 1 and 2. Do not run it; I do.
- Before/after: requests and tokens for "dollar price" ×10 people, one news item asked in
  6 wordings, "schools tomorrow" ×5.

## 7. Later things: ask where, with buttons (owner, 2026-12-25)
Seen: "can you give me the dollar in an hour?" was answered with the price now, and
nothing was said about the hour.
- A wish for later (one time or repeating; a plain message, a reminder or a live lookup)
  is never answered now. Times and the common wordings are read by code where they are
  clear («یک ساعت دیگه», «نیم ساعت دیگه», «فردا ساعت 9», «هر روز صبح 9», "in 2 hours",
  also with «میتونی ... بگی»); otherwise the model calls set_reminder. No model request when
  code can read it.
- Asked in a group: one short line and two buttons, e.g. «ساعت 23:13 قیمت دلار را
  می‌فرستم. کجا؟» [همین‌جا] [خصوصی]. Only the one who asked may press (others get a short
  notice). Pressed: the same message becomes the confirmation («باشه، ساعت 23:13 قیمت
  دلار را همین‌جا جواب می‌دهم.») with one button «لغو». No press within 10 minutes, or by the
  due time when that is sooner: it is kept for here, and the message says so.
- When the place was said («تو پیوی بگو») or the talk is private, no question is asked:
  confirmation and «لغو» only.
- «خصوصی» chosen by somebody who never started the bot: say so in one line with a button
  that opens the bot's chat; once started it is confirmed there. Never lose the wish.
- At its time: in a group it REPLIES to the message that asked (needs its id kept; when
  that message is gone, a normal message naming the person); in private a normal message.
  A live lookup is fetched at that moment; when the source does not answer, retry for
  10 minutes, then say honestly that it could not be fetched.
- Unclear time: ask with buttons (e.g. [30 دقیقه] [1 ساعت] [فردا صبح]), not with a
  question to type. In general, wherever the bot needs a choice among a few known things
  it asks with buttons, and the press goes on by itself without a model request.
- Buttons and wishes survive a restart (rows, expand-only migration).

## 8. The line while working
- No button under it (the stop button goes away; a typed «بس کن» / "stop" still stops the
  run).
- Only what is being done now, short, with two dots at the end: «در حال جست‌وجو..»,
  «در حال گرفتن قیمت دلار..», «در حال خواندن صفحه..», «در حال بررسی خبر..». Not "I am looking for
  <the question>". It changes when the step changes, and becomes the answer.
- Not shown for answers that need no wait (memory, prices at hand).

## 9. Sources: kept, not shown (owner, 2026-12-25)
Replaces the «منابع» button of section 4.
- No source list, link, site name line or source button in or under an answer. The bot
  keeps the sources with the answer (also a shared one) as now.
- Asked for («منبعش چیه؟», «از کجا میگی؟», «لینکش رو بده», "source?"), in reply to an answer or
  right after it: code sends them, at most 5, title as the link, without a model request.
  None kept: say honestly that it came from general knowledge.
- Naming who said it stays in the text only where it is part of the answer itself (a claim
  resting on one publisher: «فقط العربیه گفته»).
- Tokens: the model is not told about sources more than the rule "do not list sources; the
  bot has them". No addresses in history sent to the model (today a "[sources: …]" line goes
  along with every turn), in stored answers given as context, or in search results where a
  short number can stand for the address (`open_page` then takes the number). Checking
  of quotes and of numbers against pages works as before. Report tokens before/after.
