# SPEC-5: how Nil writes and how it starts (owner, 2026-12-25)

Owner: answers must use what Telegram gives (code, paragraphs, a summary, long parts and sources folded under a bar that opens when pressed), not flat text; and when someone asks, first reply to them with a short line, then start searching.

Source: https://core.telegram.org/bots/api#rich-message-formatting-options (Bot API 10.1/10.2), `sendRichMessage`, `editMessageText` with `rich_message`. Client: `platform-sdk-go/tg/rich.go`.

## 1. First a reply, then the work
- Within a second of accepting a question (private and group) Nil **replies to that message** with one short line that fits it: what it is about to do ("🔎 دارم دربارهٔ … می‌گردم"). The line comes from code and the catalogue, not from a model call; a few variants, the topic taken from the question (cut, escaped, through the leak filter).
- The same message is edited as steps change (at most one edit every 2 s, only when the text changed; 429 waits), with the stop button for the asker only.
- The finished answer **replaces that same message**. No message comes and goes. If the edit is refused, the answer is sent as a reply and the first message is removed.
- A question answered at once (sum, bank, one price) goes out directly, without the first line, when it is ready within 700 ms.
- Failure and stop also end in that same message, with the retry button.
- The private draft (`sendMessageDraft`) is no longer used for this.

## 2. The shape of an answer
1. **The answer first**: one or two sentences, the key figure or name in bold.
2. Then only what is needed: short paragraphs (at most 3 lines), a list for 3 or more parallel things, steps numbered, a table for comparing (at most 4 columns), code in a code block with its language, commands and values to copy in inline code.
3. Anything longer (background, details, how it was found, long lists, the full text behind a summary) goes in a **folded section** with a title that says what is inside.
4. **Sources are always folded**, "منابع (5)", one line each: title and site as a link. Never a loose list of addresses, never a raw URL in the text.
5. A heading only when the answer has two or more parts. A short question gets a short answer with no decoration. At most one emoji at the start of a heading, none in running text.
6. Money, a warning, a deadline and "I am not sure" are never folded.
7. No hashtags unless asked for.
In a group: the answer in at most about 6 visible lines, the rest folded.

The system prompt gets these as rules, with two short examples (one fa, one en). Folded sections are written by the model as
`:::fold Title` … `:::` on lines of their own; code turns them into Telegram's form. An unclosed one is closed at the end; nesting is flattened.

## 3. Writing it
`internal/format` parses the model's Markdown once into blocks and renders two forms:
- **Rich** (HTML for `sendRichMessage`, `is_rtl` from the answer's language): h3/h4, p, ul/ol, table, pre+code with language, blockquote, details/summary, mark, a. Check every tag against the HTML section of the document.
- **Plain** (today's HTML, parse_mode): fold → bold title + `<blockquote expandable>`; table → aligned `<pre>`; heading → bold; `<pre><code class="language-x">`.
Rich is tried first; refused (400/404) → plain, as `botkit/screen.go` does. Reuse its `refused`, do not copy it.
- Limits: rich 32768 characters, 500 blocks, 20 columns; plain is split at 4096 without cutting a fold, a table or a code block.
- Everything the model wrote is escaped; only our tags survive. No media, button, map or `tg://` tag from the model.
- Links: in rich a labelled link is allowed, because Telegram shows the full address before opening; only addresses the run has seen (`session.Links` stays). In plain: label and site, linked.
- The leak filter and the rules-quote check run on the text the person will see, folded parts included.
- Latin digits everywhere, as now.
- `[صفحه‌آرایی]` switch in the settings (`rich_answers`, default on) with the coverage test, and in API-2.md.

## 4. Search noise
The search client sends `X-Real-IP: 127.0.0.1` and `X-Forwarded-For: 127.0.0.1`: SearXNG logs an error for every request without them.
Seen live: "weather tehran" returned a German town first. Pass the asker's language and, for Persian or Iran-related questions, a region, and say in the query what the person means.

## Tests
A golden file of 12 answers (short fact, price, steps, comparison table, code, long with folds, unclosed fold, hostile HTML, link outside the run, 6000 characters, Persian with English names, list of sources) in both forms, each valid for its form; first reply within the step order; one message from start to end; refused rich falls back once; stop by somebody else does nothing.
