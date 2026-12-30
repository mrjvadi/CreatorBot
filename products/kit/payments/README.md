# kit/payments

The payment engine every bot compiles in. The **code** is shared, the **money**
is not: each bot keeps its own methods, keys, cards and records in its own
database, under forced row-level security. Panel and public routes: `API.md`.
Gateway contract: `gateway/gateway.go`. Spec: `../SPEC-PAYMENTS.md`. Panel pages:
`products/webkit/src/payments` (how to mount them: `products/webkit/README.md`).

## Parts

| folder | what |
|---|---|
| `.` | methods, cards, lists, checkout, receipts, Stars, TON/TRON, gateways, deposits, review, jobs |
| `plain/` | orders and wallet top-up for a bot that has no orders of its own |
| `payhttp/` | public routes (`/pay/...`) and panel routes |
| `card/`, `bankfeed/` | card numbers (Luhn, mask); ForApp and Rikhtam messages |
| `gateway/` | one driver per provider and the registry `gateway/drivers` |

## Mounting it

1. Migration: paste `payments.SchemaSQL("<identity fn>", "<app role>")` (the
   text of `schema.sql`); a bot without orders also `plain.SchemaSQL(...)` and
   needs no wallet tables of its own. Only new tables. In the product's test:
   `payments.AssertSchema(t, ownerDSN)`; add `payments.Tables()` to its lists.
2. `payments.New(payments.Config{DB, Instance, Orders, Events, Box, Drivers:
   drivers.All(), Switch, PublicURL, BotUser, USDRate, Codes, Log})`.
3. Texts: `lang.New(log, ..., payments.Locales(), drivers.Locales())`; switches:
   `payments.Features(words, group)` (`pay_online`, `pay_sms`,
   `pay_auto_approve`, all off).
4. `payhttp.Public{...}.Register(mux)` on the public mux;
   `payhttp.Admin{...}.Register(panelMux, "/api/pay")` behind the panel gate.
5. Call `Engine.Tick(ctx)` every 20-60 seconds. Any number of processes may.
6. Bot side: `Choices`, `Open`, `PayFromWallet`, `SubmitReceipt`, `SubmitHash`,
   `AwaitingProof`, `DeclineProof`, `AskProofAgain`, `Check` (the "I paid"
   button), `Approve`, `Reject`, `Close`, `PreCheckout`, `StarsPaid`
   (invoice payload `StarsPayload(id)`), `Refund` / `MarkRefunded`, `Adopt`.

## The product's side

```go
type Orders interface {
    Payable(ctx, tx, order string, user int64) (Due, error)     // lock the order, say what is due
    Record(ctx, tx, p Payment, was State) (int64, error)        // was=="": insert; else compare-and-set, ErrDecided
    Settle(ctx, tx, p Payment) (late bool, err error)           // mark paid; late: money went to the wallet
    Paid(ctx, p Payment)                                        // after commit, at least once, idempotent
}
```

`Events` (may be nil): `Submitted`, `Held`, `Decided`, `GatewaySetup`,
`Unmatched`. The engine renders no bot message.

`order` is the product's own string ("42", "plan:7"), so a bot needs no orders
table. `Record` is the only writer of the product's payments row and is a
compare-and-set, so an old and a new version on one database cannot settle
the same payment twice.

## Rules of the engine

- One path to paid; a payment is settled once, from any state but paid and
  refunded (late proof or money reopens a failed or rejected one).
- Card and wallet-address payments never fail by themselves; only the card's
  daily room is released after the deadline. A repeated receipt, hash or Stars
  charge is refused.
- A card that was shown is switched off, never deleted or renumbered.
- Card with bank SMS on: the payer is asked price + 1..999 toman, unique among
  open and recent payments. **The extra toman is not credited**; the price is
  settled. A deposit pays by itself only when exactly one payment asks its sum.
- Online: one page per payment; a new page asks the old one first and keeps
  asking it. Verdicts: paid, held, closed, waiting. A payment with money in, a
  webhook-only provider or a silent gateway ends **held**, never failed. Another
  key or a test page on a live method is held. One provider transaction pays one
  payment. A held payment blocks a new page for that order.
- A kind with no driver in this build is listed as not ready and never offered.
- No secret, card number or page URL is logged or returned by the panel.

## Calls that come late (edge server)

A webhook, return or SMS may arrive up to 72 h late and more than once. A
notice about a closed or held payment is followed up on the schedule for two
hours even if the gateway cannot be asked at that moment. A route answers 2xx
only when the news is stored, 503 to be sent again (also while the same payment
is being asked about, and when rate-limited), 4xx only when it can never be
accepted. `X-Edge-Received-At` is used only as the arrival time of an SMS (for
"not older than 3 days" and "not before the payment"), and ignored when
unreadable, in the future or older than 72 h. Deposits are one per source id,
matched only to a payment opened before the SMS.

## Moving vpn and uploader onto it (P4, not done)

Both keep their payments and order tables; `pay_details` sits beside them, 1:1.

**vpn** (`internal/sales`, `internal/store/payments*.go`):
- `Payable`/`Settle` over its orders; top-up orders set `Due.Topup`.
- `Record`: open, review, held -> `pending`; paid -> `approved`; failed,
  rejected -> `rejected`; refunded -> `refunded`. Gateway kinds are stored as
  method `gateway`.
- The wallet method row must be adopted (enabled).
- `Adopt`: `card_number`/`card_holder` -> card method and card; `stars_rate` ->
  stars method value `rate`.
- Migration must backfill `pay_details` for pending payments, and
  `proof_declined` into `declined`.
- Refunds: `MarkRefunded` inside the `RefundOrder` transaction; wallet-only
  refunds stay as they are.
- Order fulfilment and refund-on-panel-failure stay in `Paid`.
- Tracking codes keep its space (`Codes: trackcode.New("vpn:payment:"+instance)`).

**uploader** (`internal/payment`, `internal/pay`, `internal/store/payments*.go`):
- `order` = "plan:<id>", "series:<id>", ...; no orders table needed.
- `Record`: paid -> `confirmed`, failed -> `failed`; `code_lapsed` <-> `Lapsed`;
  release and retake the discount hold here; a wallet purchase has no payments
  row, so return 0.
- Discount use and referral rewards in `Settle`.
- `Close` for given-up held, lapsed and unsent invoices.
- `Adopt`: `pay.on.*`, merchant keys, TON and TRON addresses.
- Its `GET /pay/cb/{id}` stays and calls `ReturnByID`.
- Stars refunds: `Refund(..., do)` calling Telegram inside `do`.

## Known limits

- Nothing was tried against a real gateway, Telegram, ForApp or Rikhtam.
- A crash between a wallet purchase with no payments row and `Paid` is not
  redelivered (the wallet ledger is the record).
- The public rate limit is per client address: behind the edge server all
  callers may share one, so a backlog is answered 503 and must be paced.
