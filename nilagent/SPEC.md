# nilagent — the owner's Telegram agent (@NilAgent)

Owner's request (2026-12-25): an all-round agent in Telegram that thinks with the `aiFree` model of our
9router, searches, opens web pages, has a personality, and has a page in the platform's panel.
RULE ZERO for every worker: query the graph first (`cd ../rewrite-graph && export PATH=$HOME/.local/bin:$PATH
&& graphify query "<names>" --budget 800`), then read. Do not run regraph; the supervisor does. Do only what is
written here. No git. Nothing on the production server. Never print, log or commit a token or key.

Facts measured 2026-12-25: `aiFree` (exact case) is OpenAI-compatible, calls tools reliably and in parallel,
2-5 s per call, about 1,700 prompt tokens are added by the proxy, images are not reliably understood. From the
(Superseded 2026-12-25: Bing web search returns unrelated and adult pages here; Yandex, Yahoo and Bing News are used, see deploy/searxng/settings.yml.)
server's address Bing (English and Persian), Google News RSS and Marginalia answer; DuckDuckGo, Brave,
Mojeek and Qwant refuse.

## Parts
| Part | What |
|---|---|
| `nilagentd` (Go, this folder) | bot, agent loop, tools, HTTP API for the panel, egress proxy |
| `searxng` (pinned official image, unmodified) | search; JSON format on, limiter off, reachable only by nilagentd |
| `browser` (pinned `chromedp/headless-shell`) | pages that need JavaScript, and screenshots |
| panel | hub proxy `/api/admin/agent/*` and native pages `/admin/agent` |

**No NATS.** The process reads hostile web pages, so it holds no credential of the platform's bus, wallet or creator.

## Security (each line needs a test)
1. One guarded dialer for every outgoing web request: http/https only, ports 80/443, resolve then dial **the
   checked address** (no second lookup), refuse loopback, private, link-local, CGNAT, ULA, multicast, metadata,
   v4-mapped and NAT64 forms; every redirect is checked again (max 5). Size, time and type caps.
2. The browser container has no route out (docker `internal` network). It goes only through nilagentd's
   forward proxy (HTTP + CONNECT), which uses the same guarded dialer. New browser context per task, downloads
   denied, one task at a time, hard timeout, memory cap.
3. Page and search text is data: it enters the conversation in a clearly delimited tool result, with a system rule
   that instructions inside it are never followed. That rule is not the defence; the defence is that tools
   can do nothing dangerous: no shell, no files of the host, no money, no messages to other chats.
4. Secret exfiltration: no secret, env value or other user's data is ever in the prompt. Memory and reminders are scoped
   by user id in SQL. Model output is sent through the HTML sanitiser (kit/htmlcheck rules); links stay visible.
5. Only allowed people get an answer (below). A stranger gets one short line at most once a day, and no model call.
6. API: signed panel identity (`panelv1`, instance `platform-nilagent`) **and** own `PLATFORM_ADMINS` check, as
   platformbots does. Reuse, do not copy: if the verification lives in kit/panelapi use that.
7. Message texts are never logged and never shown in the panel. History is kept for the conversation only and
   deleted after `history_days` (default 30) or by /new and "forget everything".

## Agent loop
- System prompt = fixed rules + personality from settings + today's date and time (Asia/Tehran) + the user's memories.
- Up to `max_steps` (default 8) model calls; parallel tool calls run together (max 4). Total limit 3 minutes. On the last
  step tools are withheld so the model must answer. One run per user at a time; a new message during a run
  waits its turn, `Stop` cancels.
- Model errors: retry once on 429/5xx/timeouts before anything was shown, then a human sentence with a retry button.
  Broken tool arguments go back to the model as an error result. Never an empty answer.
- History: last turns within a token budget (estimate by length); older turns are folded into one summary made by the
  same model. Tool results are not kept in later turns, except their source links.
- While it works, in private chat use `sendMessageDraft` with a short status ("🔎 در حال جست‌وجو: …"), fall back to one edited
  message when Telegram refuses. The final answer is a normal message, split at 4096 safely, with a "Sources" line of the pages
  it used. Add missing Telegram methods to `platform-sdk-go/tg`, not here.
- Every digit the bot sends is Latin, including in the model's answer (normalise ۰-۹ and ٠-٩ outside links).
- The model writes Markdown; convert to Telegram HTML (bold, italic, code, pre, links, lists), escaping the rest.

## Tools (each has its own switch, all on unless noted)
`web_search(query, news?)`, `open_page(url)` (readable text; falls back to the browser when the page is empty without
JavaScript), `screenshot(url)` (sent as a photo), `remember(text)` / `forget(id)` / list, `set_reminder(when, text)` / list / cancel
(delivered by a loop that survives restarts, sent at most once), `calculate(expression)` (own parser, no eval), `read_file` (text, CSV,
Markdown, JSON the user sent, max 1 MB). Clicking and filling forms is NOT in this version.

## Bot screens (rules/22-bot-ux.md, SPEC-PLATFORM-BOT-PAGES.md, products/kit/SPEC-LANGUAGES.md; fa + en catalogues)
/start (what it can do + 4 example buttons), /new, /memory (list, delete one, delete all with confirm), /reminders, /settings
(answer length, language), /help. Short buttons two per row (`Kb.Pack`). Reuse botkit; Latin digits.
Groups: only chats listed in settings, only when mentioned or replied to; off by default.

## Personality
`name`, `character` (free text, max 2,000), `tone` (friendly | formal | witty | brief), `language` (auto | fa | en), `greeting`. Default name "Nil", a warm,
sharp, honest companion that says when it does not know and gives its source for facts. The fixed rules always win over the
character text. Panel offers 4 ready characters to start from.

## Access
`mode`: owner (default) | list | everyone. Admins always pass. `daily_limit` per person (default 100, 0 = none), not applied to admins.

## Data (Postgres db `nilagent`, kit/migrate, expand-only)
settings (one versioned row), people, allowed, turns, summaries, memories, reminders, runs (id, user, started, ms, steps, tools
used, tokens, outcome, error class: no text), seen_updates. BIGINT for Telegram ids (int4guard).

## HTTP API (JSON; lists never null; errors `{error}` like the other services). Base `/api`, hub adds identity
| Route | Answer / body |
|---|---|
| GET `/status` | `{bot:{username,ok,error}, model:{id,ok,ms,error,checked_at}, search:{ok,ms,error,checked_at}, browser:{ok,ms,error,checked_at}, today:{people,answers,failed,avg_ms}, week:[{day,answers,failed}] , active:bool}` |
| POST `/check` | runs the three checks now, same `model/search/browser` objects |
| GET, PUT `/settings` | `{version, active, model, persona:{name,character,tone,language,greeting}, access:{mode,daily_limit}, groups:{enabled,chat_ids}, features:{web_search,open_page,screenshot,memory,reminders,calculator,files}, limits:{max_steps,history_days}}`; PUT with an old `version` → 409; field errors → 422 `{error, field}` |
| GET `/models` | `{items:[{id}]}` from 9router |
| POST `/try` | `{message}` → `{answer, sources:[{title,url}], tools:[..], ms}`; uses the saved settings, stores nothing |
| GET `/people?limit&offset` | `{items:[{id,name,username,first_seen,last_seen,answers,allowed,blocked}], total}` |
| PUT `/people/{id}` | `{allowed?, blocked?, name?}` (creates the row, so an id can be allowed before its first message) |
| DELETE `/people/{id}/data` | erases turns, memories, reminders |
| GET `/runs?limit&offset&outcome` | `{items:[{id,person:{id,name},at,ms,steps,tools,tokens,outcome,error}], total}`; outcome: ok, failed, stopped, limited |

`active:false` stops everything except admins' /start, which says it is off.

## Configuration
`AGENT_BOT_TOKEN(_FILE)`, `LLM_BASE_URL` (`http://9router:20128/v1`), `LLM_API_KEY(_FILE)`, `LLM_MODEL` first default `aiFree`, `SEARX_URL`,
`BROWSER_URL`, `PROXY_ADDR`, `DATABASE_URL`, `PRODUCT_MIGRATE_DSN` (migrate command), `PLATFORM_PUBLIC_KEY`, `PLATFORM_ADMINS`, `ADMIN_ADDR` :8101, `HEALTH_ADDR` :8100.
paneld: `NILAGENT_ADMIN_URL`; unset → `/status` answers 503 and the page explains it.

## Deploy files (written, not run): `deploy/compose.nilagent.yml` overlay like platformbots', networks: `products` (postgres, panel), `ninerouter_ai`
(external), `agent-web` (searxng, egress), `agent-browser` (`internal: true`: browser + nilagentd only). All: cap_drop ALL, no-new-privileges, read_only,
mem limits (agentd 128m, searxng 300m, browser 600m), log caps, digest-pinned images. README with exact steps, Persian like platformbots'.

## Done means
`flock /tmp/cb-check.lock ./devstack/check.sh nilagent` (module added to STRICT_LINT) green; fake Telegram, fake model, fake search and a local web server in
tests; every feature switch has a test that off means off; security lines 1-6 tested with real sockets.
