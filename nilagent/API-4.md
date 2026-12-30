# nilagent panel API, version 4

Everything in `API-3.md` stays unless changed here. Same base `/api`, identity and error shape.

## New settings (GET, PUT /settings)

An omitted field keeps the stored value. All five are also group switches (`PUT /groups/{id}` `settings.features`): a group can
switch off what the platform allows, never switch on.

| Field | Default | Meaning |
|---|---|---|
| `features.more_button` | true | Details go behind «توضیح بیشتر»; off, the whole answer is sent |
| `features.shared_answers` | true | One answer for everybody while it holds (also needs `features.knowledge`) |
| `features.refresh_button` | true | «تازه کن» under answers that change |
| `features.followups` | true | One follow-up question button at most (never in groups) |
| `features.premium_emoji` | true | The `nilteam` custom emoji pack is drawn into what the bot sends |

## Knowledge entries

`GET /knowledge` and `GET /knowledge/{id}` gain:

```json
{"topic": "افزایش یارانه", "keywords": ["یارانه", "وزیر اقتصاد"]}
```

* `hits` (already there) is how often the entry was given; `expires_at` is "valid until".
* `kind` also has `news`, `weather`, `schedule` and `sport` (shared answers).
* `question` of a forwarded piece of news is the news text.

`PUT /knowledge/{id}` also takes `topic` (at most 200 characters) and `keywords` (at most 12, at most 40 characters each; they are
normalised and repeats dropped). `422` names `topic` or `keywords`. Changing `answer`, `verdict` or `correct_text` drops the short
form and the «توضیح بیشتر» part that were stored, so what was typed is what is given. Delete and lock work as before; a locked
entry always holds and no new run replaces it.

`today.answered` counts answers given without a model request: from the bank and plain prices written by code.

## Learned answers

`GET /learned` `class` is empty, `talk` or `live`. The class `fact` is gone: a factual answer is a knowledge entry now. Old `fact`
rows are neither listed nor given, and age out. A `talk` answer longer than 220 characters is refused with `422`.

## Try (POST /try)

`answer` is the short part and the part behind the button joined; no `:::` mark is ever in it.

## Nothing else changes

No route was added or removed. Wishes for later are reminders (no route of their own); `DELETE /people/{id}/data` removes a
person's. What buttons open (`answers` table) is not served and is pruned after 30 days.
