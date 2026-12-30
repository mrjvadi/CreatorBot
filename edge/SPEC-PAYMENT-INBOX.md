# Payment calls through the edge, never lost

Owner, 2026-12-27, about gateways that cannot be asked afterwards (BitPay.ir, Variza, NOWPayments): «از سرور لبه استفاده کن».
A gateway's word must reach the bot even when the bot is restarting, being upgraded, or the main server does not answer.

## Routes (closed list, both on edgenode and edged; see products/kit/SPEC-PAYMENTS.md)
`GET|POST /pay/r/{token}` payer's return · `POST /pay/h/{kind}/{public id}` gateway webhook · `POST /pay/deposit/{public id}`
bank SMS · `GET /pay/cb/{id}` old uploader return. Token and ids by strict patterns; query up to 2 KB (only on /pay); body up to
64 KB with or without a declared length (some gateways send chunked), form or JSON. Everything else stays 404.

## Inbox on the edge
- The normal way is the direct one: pass on, give the gateway the bot's own answer.
- When the main server or the bot does not answer (no connection, timeout, 502, 503, 504) the edge writes the call to its
  disk, fsyncs, and only then answers 200 to a webhook or SMS (a gateway's own retries, if any, are harmless: the engine
  is idempotent), and a small neutral page to a payer's return («پرداخت شما بررسی می‌شود؛ به ربات برگردید», the host's name,
  no claim that it was paid). If it cannot be written: 503, so that the gateway tries again.
- It is sent again at 5 s, 15 s, 1 min, 5 min, then every 10 min for 72 h, oldest first per host, a few at a time, and
  removed only when the bot answered 2xx, 3xx or a definite 4xx (400, 401, 403, 404, 410; 404 only from the bot itself, not from
  a proxy that does not know the host: that one is retried). Survives restarts of the edge.
- Kept exactly: method, path and query, the raw body bytes, and the headers a signature may need (closed list: content type,
  user agent, names matching *signature*, x-*-sig, authorization, x-api-key, x-rialit-event, x-rialit-delivery), so that a signature still verifies. Marked with `X-Edge-Received-At`, set by the
  edge only (a client's own is dropped), so the engine knows when it really came; edged and the bot treat it as a hint of time.
- Limits: 64 KB a call, 50 a host a minute stored, 200 MB in all, only for hosts the main server has confirmed (the gate's
  known names); a full store refuses with 503 and is reported. A stranger must not be able to fill the disk.
- At rest: files 0600 in the edge's own volume, sealed with a key made on that edge; deleted when delivered or after 72 h.
  Logs name the host, kind and count only: never ids, bodies, headers or queries.
- The edge decides nothing about money: it is a mailbox. It never verifies a signature or answers for the bot what was paid.

## Certificates while the main server is away
Keys are never written to the edge's disk. edgenode loads into memory, at start and every 6 h, the certificates that
already exist for the confirmed names (never requests one). Remaining gap: the edge itself restarting while the main
server is down — then no TLS until it is back.

## Seen by the operator
Counts to edged with the other counters: kept now, oldest waiting, delivered later, given up. On the edge's card in the panel; monitor alerts when
one waits over 15 min or one was given up (host and time, so the owner can look at the gateway).

## Still impossible, and said so in the panel
A payer who closes BitPay.ir's page before being sent back: nothing was sent to anybody. The engine keeps such a payment
for the owner with «چیزی از درگاه شنیده نشد» instead of «ناموفق».

## Done means
Tests: bot down then up (one delivery, right order, same bytes, signature verifies), edge restarted with calls waiting, main
server away, duplicate from the gateway while one waits, full disk, flood from a stranger, unknown host, oversize, forged
X-Edge-Received-At, encoded paths, expiry. An old edge beside a new main server and the reverse work as today.
