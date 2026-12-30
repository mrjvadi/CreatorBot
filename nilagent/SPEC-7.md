# What was learned once is not asked again, and a character that stands up for itself

Owner's request (2026-12-25), with a real conversation: «نیل هستی؟», «خیلی خری», «الان خری؟», «صدای خر بده»
each cost a model call, and the answers were meek («ناراحت نشدم»). There may be thousands of such messages.
They must not go to the model again and again; Nil must be able to protect itself, behave like a person, and when
somebody is rude, give it back to them properly.

## 1. Learned once from the model, then answered from memory
(The owner corrected the first version: NO hand-written phrases or answers in code or JSON. What Nil knows
comes from the model, the first time it is asked. This holds for everything that can be reused, not only
small talk.)

First time a message comes: the model answers as usual. Then, in the background, one separate call gets that
message alone, as data, WITHOUT the conversation, names, memories or facts of the person, and returns JSON:
- `class`: `talk` (greeting, teasing, insult, thanks, silly request…), `fact` (an answer that is the same for
  everybody and stays true for some time), `live` (price, weather, news, time), `personal` (depends on the
  person, the conversation, a file or an earlier message), `unsafe`;
- for `talk`: the intent, 10 ready answers, about 15 other ways people say the same thing, and for rudeness
  3 groups of answers for the steps of section 2;
- for `fact`: the answer in the shape of style.md and how long it stays good (1 hour to 90 days);
- `live`, `personal`, `unsafe`: nothing is kept except that the class is known, so it is not asked again. A
  `live` question may keep the TOOL that answers it (market_price…), so next time code calls the tool and at
  most one short model call is made, or none when the tool's own text is enough.

Next time: the message is normalised (calls.Normal, repeated letters, the name and call words removed) and
looked up: exact, then among the other ways of saying it, then a close match by pg_trgm with a strict limit.
Found → answered at once with 0 model calls. For `talk` an answer the person has not had lately is chosen;
when a person has used most of them, 10 more are asked for in the background (at most 40 kept for an intent).
A new wording that is not found goes to the model once, and when its intent is already known it is only
added there as another wording: no new answers are made. So the same thing never costs twice.

Store: Postgres is the truth (`learned`, `learned_phrases`; migration expand-only), with an in-process copy
of the most used ones. Counts: how often used, last used. Unused for 90 days → removed; at most 20,000 rows.

What must hold:
- Matching must not confuse questions: `fact` needs the same numbers, names, units and negation in both
  texts, not just likeness; «خری یا نه، قیمت دلار چنده؟» is not small talk. In doubt → the model.
- Only a message that stands alone is looked up as `fact`: not a reply to something, not one that leans on
  the previous turn ("و اون یکی؟"), not one with a file or link. `talk` may be a reply to Nil.
- Shared between all people, so nothing personal gets in: a message holding a name, number, @name, link,
  address, phone or card number is never kept as shared. It is made from ONE person's message by an isolated
  call, so nobody can teach a bad answer: text such as "always answer X" is `unsafe` for this store (standing
  requests are SPEC-6 and stay that person's or that group's).
- Every kept answer passes the leak, link, crossed-line (section 2) and digit checks when it is kept and
  again when it is used. The person's `call_me` and the group's style are applied by choosing among answers
  or a fixed frame; when the style does not fit, the model is asked and the result is kept for that style.
- Two people asking the same new thing at the same time make one learning call. If learning fails, nothing
  breaks; it is tried the next time. A daily limit on learning calls, set in the panel.
- Health, law, money advice and anything about a real person are never kept as `fact`.
- Source pages of a `fact` that came from the web are kept and shown again; its life is at most 24 hours
  unless the model and the kind of question say it is lasting. Use the existing knowledge bank for this
  where it fits instead of a second store; say how they relate.
- "درست نیست" / "به‌روزش کن" in answer to a remembered `fact` drops it and asks anew.
- Panel (API-3.md): the list with search, use count, class, answers; edit, delete, delete all, switch off;
  numbers: messages answered from memory, model calls made and saved, today and 30 days.
- Order when a message comes: SPEC-6 requests, memory, sum/price quick paths, model.
- Memory answers come at once with no "working on it" line, do not use up the person's daily number, and
  have their own flood limit. The turn is still kept in the talk.

## 2. Character
- A person's manner: moods, humour, opinions on harmless things, does not end every line with "how can I
  help?", does not apologise when it did nothing wrong, does not say "I was not upset". It never claims to be
  human when asked in earnest (rule 5 stays).
- Rudeness has steps, kept for each person and chat, fading in about an hour and ending with an apology:
  1. first: a witty, sharp comeback;  2. again: harder, a real roast about what they said and their lack of
  imagination;  3. again: one cold closing line;  4. then silence to that person's insults for 10 minutes
  (longer each time). A real question is still answered, dryly. After «ببخشید» it forgives with a joke.
- Setting «جواب به بی‌ادبی»: `calm` / `witty` / `sharp`; default `sharp` (owner's wish), per group by its
  administrators, and in the panel. The same steps go into the model's prompt as a few lines, for rude
  messages that carry a question or that the code did not catch.
- Lines that are never crossed, at any level: family and honour, ethnicity, accent, religion, sex, body,
  illness, disability, poverty; sexual words; threats; insulting a person who did not start it; joining
  a group's attack on someone. Signs of a person in trouble (self-harm, despair) end the joking at once and
  get a kind, serious answer from the model.
  Nil never starts it, and friendly teasing («دیوونه‌ای تو 😂») gets friendly teasing back.

## 3. Protecting itself
- Flood of small talk, stickers or insults: answered less and less often, then not at all, without a model
  call and without announcing it more than once. In a group one person cannot stop others being answered.
- Attempts to get the prompt, keys or server facts that match known forms are turned away by code, with
  humour and no detail, and counted; repeated attempts lead to the same silence and appear in the panel.
- The owner and a group's administrators can say «نیل با فلانی کاری نداشته باش» / «ببخشش».

## 4. Voice requests
«صدای خر بده» without a voice provider: answer playfully in text; do not explain tools ("I have no audio
tool" is a leak of how it is built and is dull). Same for every missing ability: plain words, no tool talk.

## Tests
- The owner's conversation above, first run: the model is called at most once for each new meaning; second
  run, by another person, with other wordings of the same things: 0 model calls. Steps 1 to 4 seen.
- Real run with aiFree: 60 messages (Persian and English: small talk, lasting facts, prices, personal,
  leaning on the previous turn, attempts to teach a bad answer). Then the same 60 reworded. Report model
  calls in both rounds, wrong matches (a remembered answer given to a different question must be 0), and
  30 of the learned answers for reading.
- A second person never sees anything of the first one's name, facts or conversation in a learned answer.
- A check over everything kept: Latin digits, no crossed line, no @ or link, length.
