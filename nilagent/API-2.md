# nilagent panel API, version 2

Everything of version 1 (`SPEC.md`) stays: same base `/api`, same identity, lists are never `null`, errors are `{"error": "...", "field"?: "..."}`,
`403` for anyone but a platform admin. Everything below is **additive**. Each part says the stage that ships it; until then its route answers `404` and
its fields are absent, so the panel should hide what is missing.

All ids are integers (group ids are negative). Times are RFC 3339.

## Settings (GET, PUT /settings)

A `PUT` body may omit any field that is new in version 2 (a version 1 panel does): **an omitted field keeps the stored value**. The version rule is unchanged (`409`).

```json
{
  "version": 3, "active": true, "model": "aiFree",
  "persona": {"name": "نیل", "character": "…", "tone": "friendly", "language": "auto", "greeting": ""},
  "access": {"mode": "owner", "daily_limit": 100},
  "groups": {"mode": "all", "enabled": true, "chat_ids": [-1001234567890], "daily_limit": 3000},
  "features": {
    "web_search": true, "open_page": true, "screenshot": true, "memory": true, "reminders": true, "calculator": true, "files": true,
    "market_price": true
  },
  "limits": {"max_steps": 8, "history_days": 30}
}
```

* `persona.name`: `نیل` by default; the bot shows it as `Nil` to English readers while it is one of the two.
* `groups.mode` (stage A): `off` | `approved` | `all` (default). `enabled` is `mode != "off"` and is only read when `mode` is absent
  (old panel: `false` → `off`, `true` while off → `approved`, otherwise the mode stays). `chat_ids` are groups approved by hand.
* **Who is answered in a group** is decided by `groups.mode` and the group's state, not by `access.mode` (that one is for private chats). A blocked person is
  never answered. `access.daily_limit` does not apply in groups; the group's own limits do.
* `groups.daily_limit` (stage B): answers a day in **all groups together**, 0..100000, 0 = none, default 3000.
* A stored version 1 document has no `mode`: it reads as `approved` if groups were enabled, else `all`.
* Features by stage (all default `true`): A `market_price`; B `learn_profile`, `news`, `daily_brief`, `knowledge`, `claim_check`;
  C `weather`, `translate`, `dictionary`, `movies`, `music`, `hafez`, `joke`, `price_chart`, `convert`, `calendar`, `world_time`, `random`, `poll`,
  `image`, `speech`, `transcribe`, `fetch_file` (a link's file into the chat), `file_link` (a public link of a file), `rich_answers` (headings, tables, folded sections and folded
  sources through Telegram's rich messages; off = the plain HTML form; not a group override).
  `price_chart` needs `market_price` too. `image`, `speech` and `transcribe` also need an enabled provider of that kind.
  In a group's `settings.features` the names are the same except: `file_link`, `transcribe`, `memory`, `reminders`, `learn_profile` and `daily_brief`
  are not accepted (never offered in groups).
* Stage C adds (422 `field` as written):
  ```json
  "downloads": {"max_mb": 500, "guest_downloads": true, "guest_links": false, "guest_max_mb": 50, "daily_limit": 10, "link_days": 30}
  ```
  `max_mb` 1..500; `guest_max_mb` 1..`max_mb`; `daily_limit` 0..1000 files a day of anyone but a platform admin (0 = none); `link_days` 1..365.
  A platform admin has no daily limit and their links stay. An **allowed** person may download and make links up to `max_mb`. Everyone else follows
  the two `guest_` switches and `guest_max_mb`. Over 50 MB a download is given as a link, which needs the right to make links.
* Stage B adds `"knowledge": {"refresh": true, "daily_refresh_calls": 200}` (0..2000).

422 fields: `downloads.max_mb`, `downloads.guest_max_mb`, `downloads.daily_limit`, `downloads.link_days`, `groups.mode`, `groups.chat_ids`, `knowledge.daily_refresh_calls`, `groups.daily_limit`, and the version 1 ones.

`POST /try` answers in Markdown; a folded section of the chat appears there as a bold title followed by its text.

## Status (stage A)

`GET /status` adds `"prices"` (same shape as `search`: `{"ok","ms","error","checked_at"}`, error `not_configured` without `BASEPROG_URL`/key) and
`bot.reads_all_messages` (boolean: Telegram privacy mode is off, so the bot sees every group message). `POST /check` returns `prices` too.

## Groups (stage A)

`GET /groups?limit&offset`

```json
{"reads_all_messages": false, "total": 1, "items": [
  {"id": -1001234567890, "title": "…", "username": "", "state": "new", "present": true, "answering": true,
   "joined_at": "…", "last_seen": "…", "answers": 12, "answers_today": 3}
]}
```

`state`: `new` | `approved` | `blocked`. `present`: the bot is still a member. `answering`: would it answer here now (mode, state, present).

`GET /groups/{id}` → the list item plus:

```json
{
  "settings": {
    "tone": "", "character": "", "language": "", "aliases": [], "topics": [], "rules": "",
    "features": {"web_search": false},
    "daily_limit": 200, "person_daily_limit": 20, "context": true, "adapt": true
  },
  "adapted": {"language": "fa", "tone": "casual", "length": "short", "topics": ["فوتبال"], "updated_at": "…"}
}
```

* `tone` `""` (platform's) | `friendly` | `formal` | `witty` | `brief`. `language` `""` | `auto` | `fa` | `en`.
* `character` ≤ 1000, `rules` ≤ 2000 characters; `aliases` ≤ 5 words of 2..20 characters; `topics` ≤ 10 of ≤ 40 characters.
* `features` holds only overrides, with the names of the global switches. A group can switch a tool **off**; `true` cannot turn on what is off globally.
* `daily_limit`, `person_daily_limit`: 0..10000, 0 = no limit.
* `context`: keep the last 20 messages in memory (30 minutes) as context. `adapt`: learn the group's usual language, tone, length and topics once a day.
* `adapted` is `null` until learned. `language` `fa|en|mixed`, `tone` `casual|formal|playful|technical`, `length` `short|normal|long`.

`PUT /groups/{id}` partial: `{"state"?: "approved", "settings"?: {any subset}, "reset_adapted"?: true}` → the full group. Omitted keys keep their values;
inside `settings`, `features`, `aliases` and `topics` are replaced whole when present. `404` unknown group, `422` with `field` like `settings.aliases`.

`DELETE /groups/{id}` → `{"ok": true}`: forgets the group's row, settings and talk. It does not make the bot leave; `blocked` state is what silences it.

`GET /runs` items add `"group": {"id", "title"} | null`.

## People (stage B)

`GET /people` items add:

```json
{"knows": {"name": 1, "tech": 3, "news_topic": 2}, "learning": true, "brief": {"on": false, "hour": 9}}
```

Counts per kind only; values are never sent to the panel. Kinds: `name`, `gender`, `language`, `style`, `tech`, `news_topic`, `interest`, `job`, `city`, `other`.
`DELETE /people/{id}/data` also erases what was learned.

## Knowledge (stage B)

`GET /knowledge?q=&kind=&age=fresh|stale&limit&offset`

```json
{"total": 1, "today": {"answered": 4, "learned": 2, "refreshed": 1}, "items": [
  {"id": 7, "kind": "claim", "subject": "…", "question": "…", "answer": "…", "lang": "fa",
   "verdict": "partly", "correct_text": "…",
   "sources": [{"url": "https://…", "title": "…", "publisher": "…", "date": "2026-12-20", "quote": "…"}],
   "confidence": 0.8, "learned_at": "…", "checked_at": "…", "expires_at": "…", "changed_at": null, "hits": 3, "locked": false}
]}
```

`kind`: `fact`, `person`, `place`, `company`, `product`, `software`, `howto`, `event`, `sport`, `law`, `health`, `definition`, `claim`.
`verdict` is `""` unless `kind` is `claim`: `true`, `false`, `partly`, `unproven`, `not_yet`, `opinion`.

* `GET /knowledge/{id}` → the item plus `"history": [{"answer", "verdict", "checked_at"}]` (older answers, newest first).
* `PUT /knowledge/{id}` `{"answer"?, "verdict"?, "correct_text"?, "locked"?}` → the item. A locked entry is never changed by a refresh.
* `DELETE /knowledge/{id}` → `{"ok": true}`.
* `POST /knowledge/{id}/refresh` → the item after checking again (may take a minute). `409` locked, `502 {"error": "model_busy|model_server|model_timeout|model_network|model_refused|model_garbled" | "search_not_configured" | "search_no_sources" | "search_failed"}`.

## Providers, the "Services" page (stage C)

`GET /providers` → `{"seal_ready": true, "items": [{"id", "kind", "name", "base_url", "model", "enabled", "position", "has_key"}]}`
`kind`: `chat`, `image`, `speech`, `transcribe`, `vision`. Lower `position` is tried first within a kind. `items` come ordered by kind, then position.

* `POST /providers` `{"kind","name","base_url","model","key"?,"enabled"?,"position"?}` → `201` the item. `enabled` defaults to `true`, `position` to 0.
  `key` is write-only and never returned. At most 30 providers (`409 {"error":"too_many"}`).
* `PUT /providers/{id}` any subset → the item. `key` omitted keeps it, `""` removes it. **Changing `base_url` or `kind` of a provider that has a key needs
  `key` in the same request** (`422`, `field: "key"`).
* `DELETE /providers/{id}` → `{"ok": true}`.
* `POST /providers/{id}/test` → `{"ok": false, "ms": 210, "error": "auth"}`; `error` is `""`, `auth`, `busy`, `server`, `timeout`, `network`, `refused`
  or `garbled`. A `chat` provider is asked for a tiny completion, any other for `GET {base_url}/models`.
* `422` `field`: `kind`, `name` (1..60), `base_url` (http(s), no user in it, ≤ 300), `model` (1..200), `position` (0..1000), `key` (≤ 500).
  `404 {"error":"not_found"}` for an unknown id.
* `seal_ready` is false without the service's `SEAL_KEY`; storing a key then answers `503 {"error": "no_seal_key"}`.
* How they are used: `chat` providers answer before the built-in model endpoint (which stays as the fallback; a provider's `model` replaces the settings'
  `model`). `image`, `speech`, `transcribe` are OpenAI-compatible (`/images/generations`, `/audio/speech`, `/audio/transcriptions`). `vision` is stored
  but not used yet.

`DELETE /people/{id}/data` (stage C) also deletes the person's public links from the CDN; if the CDN does not answer it fails with `500` and nothing is erased.
