# kit/payments HTTP routes

## Panel (`payhttp.Admin`, under the product's prefix, here `/api/pay`)

The product's panel gate authenticates. Permissions: **view**, **review**,
**manage** (vpn: can_payments = view+review, can_settings = view+manage).
Missing permission: 403. All lists are `[]`, never null. Times are RFC3339.
Money is an integer in the minor unit of its currency.

Errors: `{"error":"<text>","code":"not_found|invalid|state|duplicate|busy|internal"}`
with 404, 400, 409, 409, 409, 500. For `invalid` the text is English detail. A
body that is not the expected JSON is answered by kit/panelapi (400).

| route | perm | body | answer |
|---|---|---|---|
| GET /methods | view | | `Overview` |
| PUT /methods/{kind} | manage | `MethodBody` | `Method` |
| POST /methods/order | manage | `{"kinds":["card","zarinpal"]}` | `{"ok":true}` |
| POST /methods/{kind}/test | manage | | `{"supported":true,"ok":false,"message":""}` |
| GET /methods/{kind}/access | view | | `{"access":[{"user_id":1,"mode":"allow","note":"","by":2,"at":"…"}]}` |
| PUT /methods/{kind}/access | manage | `{"user_id":1,"mode":"allow"\|"block"\|"","note":""}` | `{"ok":true}` |
| POST /cards | manage | `CardBody` | `{"id":3}` |
| PUT /cards/{id} | manage | `CardBody` (number "" keeps it) | `{"id":3}` |
| DELETE /cards/{id} | manage | | `{"deleted":true}` (false: shown, so only switched off) |
| POST /cards/order | manage | `{"ids":[2,1]}` (the list's order; which card a payer gets stays random) | `{"ok":true}` |
| GET /payments | view | query below | `{"payments":[Payment]}` |
| GET /payments/{id} | view | | `Detail` |
| POST /payments/{id}/approve | review | | `Detail` |
| POST /payments/{id}/reject | review | | `Detail` |
| POST /payments/{id}/ask | review | (asks the gateway now) | `Detail` |
| GET /deposits | view | `status`, `before` (id) | `{"deposits":[Deposit]}`, 50 per page |
| POST /deposits/{id}/attach | review | `{"code":"<tracking code>"}` | `Detail` |

`GET /payments` query: `tab` = "" (all) `review`, `held`, `paid` (with
refunded), `failed` (with rejected), `waiting`; `kind`; `user_id`; `code`;
`before` (id, keyset); `limit`. Unknown tab: 400.

Methods are saved by kind: `version` 0 creates, otherwise it must equal the
current one (else 409 `state`).

### Shapes

`Overview`
```json
{"methods":[Method],"kinds":[Kind],"cards":[Card],
 "switches":{"pay_online":false,"pay_sms":false,"pay_auto_approve":false},
 "public_url":"https://…"}
```
`Kind`
```json
{"kind":"zarinpal","label":"","note":"","online":true,"currency":"IRT","min":0,"max":0,
 "public_address":false,"docs":"","can_test":false,"unproven":false,"warning":"",
 "fields":[{"name":"merchant","label":"","help":"","kind":"text|number|switch","secret":true,"required":true,"max":100}]}
```
`can_test` false: show no test button. `unproven` true: show `warning`.

`Method`
```json
{"kind":"card","label":"","note":"","enabled":true,"position":1,"min":0,"max":0,
 "min_account_days":0,"auto_approve_minutes":0,"version":1,
 "ready":false,"reason":"pay.not_ready.no_card","reason_text":"…","problem":"",
 "values":{"sms":"1"},"secrets_set":["forapp_key"],
 "webhook_url":"","deposit_url":"https://…/pay/deposit/<public id>"}
```
`problem` is the gateway's refusal of the keys or address. `webhook_url` is set
for every kind but card, and only used by gateways that call back.

`MethodBody`
```json
{"label":"","enabled":true,"min":0,"max":0,"note":"","min_account_days":0,
 "auto_approve_minutes":0,"values":{"merchant":"…"},"clear":["merchant"],"version":1}
```
A secret left out or "" keeps the stored one; `clear` removes secrets.
Card fields: `sms`, `deadline_minutes`, `forapp_key`, `rikhtam_key`; stars:
`rate`; ton/tron: `address`; dollar gateways: `usd_rate`.

`Card` (number always masked)
```json
{"id":3,"number":"603799******7893","holder":"","bank":"","daily_cap":0,"used_today":0,"enabled":true,"shown":false}
```
`CardBody`: `{"number":"6037…","holder":"","bank":"","daily_cap":0,"enabled":true}`

`Payment`
```json
{"id":7,"code":"…","order":"12","user_id":1,"kind":"card","kind_label":"…",
 "state":"open|review|held|paid|failed|rejected|refunded",
 "price":50000,"currency":"IRT","asked":50123,"asked_currency":"IRT","title":"…",
 "reference":"","receipt_file_id":"","receipt_kind":"photo|document|",
 "card":null,"held_reason":"","held_text":"","money_in":false,"late":false,"lapsed":false,
 "test":false,"decided_by":0,"decided_at":null,"created_at":"…"}
```
`card` is a `Card` or null. The receipt picture is a Telegram file id: the
product serves it.

`Detail`: `{"payment":Payment,"events":[{"kind":"opened","actor":0,"note":"","at":"…"}],"changed":true}`
`changed` false: it had been decided already.

`Deposit`
```json
{"id":1,"source":"forapp|rikhtam","amount_rial":501230,"bank":"","sender":"","body":"…",
 "received_at":"…","status":"matched|unmatched|ambiguous|ignored","note":"","note_text":"","payment_id":0,
 "payment_code":""}
```

## Public (`payhttp.Public`, no login, 64 KB, 2/s burst 30 per address)

| route | who | answers |
|---|---|---|
| GET, POST /pay/r/{token} | the payer's browser | a small HTML page; 404 unknown token; 503 try again |
| POST /pay/h/{kind}/{public id} | a gateway | 200 `OK`; 403 not the gateway's; 404 unknown; 503 send again |
| POST /pay/deposit/{public id} | ForApp (`X-API-Key`, JSON) or Rikhtam (form with `key`) | `{"ok":true}`, `{"ok":true,"test":true}`; 403 wrong key or id; 400 unreadable or cannot attach; 404 (Rikhtam) paid nothing, but stored; 503 send again |

Token and public id are 24 characters of `[A-Za-z0-9_-]`. 413: body too large.
Optional `X-Edge-Received-At` (RFC3339), see README.md.
