# nilagent panel API, version 3

Everything in `API-2.md` stays; this only adds. Same base `/api`, identity and error shape.

## New settings (GET, PUT /settings)

An omitted field keeps the stored value.

| Field | Values | Default | Meaning |
|---|---|---|---|
| `persona.rudeness` | `calm`, `witty`, `sharp` | `sharp` | How rudeness is answered |
| `features.requests` | bool | true | Standing requests are kept and applied |
| `features.group_requests` | bool | true | Administrators may set requests for a whole group |
| `features.reactions` | bool | true | Emoji reactions asked for by a request |
| `features.learned_answers` | bool | true | What the model was asked once is answered from memory |
| `limits.daily_learning` | 0–5000 | 200 | Model calls a day that teach the memory; 0 is none |

Group settings (`PUT /groups/{id}`): `settings.rudeness` is `""` (the platform's), `calm`, `witty` or `sharp`; `settings.features` accepts
`requests`, `group_requests`, `reactions`, `learned_answers` (a group can switch off what the platform allows, never switch on).

## Model quota

`GET /status` has `model_limited_since`: null, or the time (RFC 3339) from which the model endpoint has been refusing for a spent quota or rate
limit (HTTP 429 or 402). Meanwhile calls are held back (the endpoint's `Retry-After`, else 30 s doubling to 15 min); memory, requests,
commands, sums, bank answers and prices still work, a chat is told at most once in 10 minutes, and the admins are told once per outage.
It is held in memory: after a restart it is null until a call is refused again. Such runs have `error_class` `model_busy`.

## Standing requests

`GET /groups/{id}/requests` and `GET /people/{id}/requests`:

```json
{"max": 20, "items": [{"id": 4, "kind": "reply", "trigger": "خوبی سلامتی", "action": "قربونت", "fields": {}, "created_by": 7, "created_at": "2026-12-25T10:00:00Z"}]}
```

* `kind`: `call_me` (`action` is the name; people only), `reply` (`trigger` → `action`; `fields.direction: true` means `action` is a direction
  for the model, else it is sent as it is), `react` (`action` is the emoji; `trigger` the phrase, or `fields.on: "reply_to_me"`),
  `style` (`fields.length` short|long, `tone` friendly|formal|witty|brief, `emoji` none|few|many, `rich` bool, `language` fa|en; `action` a free
  note or empty), `habit` (`action` is the line).
* `fields` leaves out what is not set. `created_by` is 0 after that person's data was erased.

`DELETE /groups/{id}/requests/{rid}`, `DELETE /people/{id}/requests/{rid}` → `{"ok": true}`; `404` when that scope has no such id.
There is no route that creates or changes a request: they come from what people say. `DELETE /people/{id}/data` removes a person's requests;
`DELETE /groups/{id}` the group's.

## Learned answers

`GET /learned?q=&class=&limit=&offset=` (`class` empty, `talk` or `live`; `limit` 50, at most 200), the most used first:

```json
{"total": 1,
 "items": [{"id": 4, "class": "talk", "intent": "insult_animal", "style": "|sharp", "answers": [], "steps": [["..."], ["..."], ["..."]],
   "rude": 2, "tool": "", "phrases": ["خیلی خر"], "uses": 12, "last_used": "2026-12-25T10:00:00Z", "created_at": "2026-12-25T09:00:00Z",
   "expires_at": null}],
 "today": {"answered_from_memory": 14, "learning_calls": 6, "model_calls": 31, "probes": 0},
 "days30": {"answered_from_memory": 120, "learning_calls": 40, "model_calls": 300, "probes": 5}}
```

* `q` looks in the wordings, the intent and the answers. `phrases` are lookup keys (normalised, without the agent's name), at most 30.
  `«name»` is the name said alone, `«sticker»…` a sticker.
* `style` is a 12-character fingerprint of the tone the answers were made for (persona name, tone and character, the group's rules, standing
  requests), with `|calm`, `|witty` or `|sharp` after it for rude entries. When any of those changes, the old entries are no longer used and
  age out; do not show it as text.
* `rude` 0: `answers` is used and `steps` is empty. Above 0: `steps` holds three lists (first, again, last) and `answers` is empty.
* `answered_from_memory` is also the number of model calls saved. `model_calls` counts the calls of answering (steps) and of learning, not
  other side calls. `probes` are attempts at the secrets turned away by code.
* Personal and unsafe messages are not listed: only a hash of their words is stored.

`PUT /learned/{id}` with `{"answers": [...]}` or, for a rude entry, `{"steps": [[...],[...],[...]]}`. 1 to 40 answers a list. An answer with a
link, `@`, non-Latin digits, a crossed-line word, a secret or too long (220) is refused with `422`.
`DELETE /learned/{id}` removes one, `DELETE /learned` all; both → `{"ok": true}`. To switch it all off use `features.learned_answers`.
