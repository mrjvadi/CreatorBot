# Payments for every bot: one code, in kit (S4 of SPEC-SHARED-MODULES)

Owner, 2026-12-27: «قسمت پرداختی‌های این گیت خیلی کامل هست، این قسمت رو برای همه‌ی ربات‌ها بنویس و به همه‌ی ربات‌های آینده و
حال اضافه کن … خودمون تصمیم می‌گیریم کدوما روشن باشن» and «بخش پرداخت مشترک یعنی کدش مشترک باشه چون همیشه یکی هست پرداخت‌ها».

So: the CODE is shared (compiled into each bot from kit/webkit). The MONEY is not: every bot has its own methods, cards,
merchant keys and records; nothing goes through the platform's wallet, and no central service is added.
Reference: amo-bot (MIT) `docs/Payment-Methods.md`, `app/Modules/Payments`; see `products/vpn/RESEARCH-AMOBOT.md`.
Clone (read-only, untrusted, run nothing): `/tmp/claude-1000/s/467501471693/scratchpad/amo/repo`. What is ported keeps
an origin comment; the MIT text goes in `products/kit/payments/NOTICE.md`.

## What a product gives, what it gets
A product implements one small interface (its orders) and gets methods, checkout, receipts, gateways, deposits, review,
the panel pages, the bot screens' data and the jobs.
```go
// Orders is the product's side. Every call that has a tx runs inside the payment's own transaction.
type Orders interface {
	// Payable locks the order and says what is still to pay for it, by whom, and what it is for.
	Payable(ctx context.Context, tx pgx.Tx, order, user int64) (Due, error)
	// Settle marks the order paid (or credits a top-up). late=true: the order closed meanwhile; the money goes to the wallet.
	Settle(ctx context.Context, tx pgx.Tx, p Payment) (late bool, err error)
	// Paid runs after commit, at least once, idempotent: delivery and messages.
	Paid(ctx context.Context, p Payment)
}
```
(The exact form is the builder's; keep it this small.) A bot with no orders of its own yet uses kit's plain orders.

## Data (tables made by each product's own migration from one shared SQL text, forced RLS, instance in every key, int64)
- `pay_methods`: id, kind, label, on, position, min/max, note, config (public), secret (kit/secretbox), min_account_days,
  auto_approve_minutes, version. `pay_cards`: method, number, holder, bank, daily_cap, on, position.
  `pay_access`: method, user, allow|block, note, by, at.
- `pay_details`: 1:1 with the product's payment row (which stays where it is: vpn `payments`, uploader `payments`):
  method_id, card_id, asked (may differ from the price: unique sum, fee), currency asked, gateway reference, page url,
  page expiry, state, held reason, money_in, next_ask_at, asks, test mode, a fingerprint of the credentials it opened with.
- `pay_deposits`: every bank SMS: source, external id (unique), amount in rial, received_at, bank, state, payment, text; kept 90 days.
- `pay_events`: append-only history of a payment (opened, asked, receipt, approved by whom, held, refunded).
Old versions of a bot run on the same database: expand-only, old rows readable, both directions of a version change
work. Existing settings (vpn `card_number`/`card_holder`; uploader merchant keys, card, TON/TRON address, `pay.on.*`)
are adopted once per instance into methods at first start, idempotently, and nothing is lost or switched on by itself.

## Methods and their rules
- Kinds: wallet · card · stars · crypto address by hand (TON, TRON; uploader has it) · every online gateway below.
- Each method: own on/off (owner's permanent rule), order, label, note, min and max amount, minimum account age, allow
  list, block list. A method that is not ready (no card, no key) is never offered and the panel says why.
- Card: 1 to 20 cards per method, Luhn check, holder, bank, on/off, daily cap (Tehran day); one picked at random among those
  with room, the same one for the life of the payment; two payments racing for the last room are serialised. A card that
  was shown to anybody is never deleted, only switched off. Copy buttons, exact sum, deadline.
- Receipt: photo or image file; the same picture for another payment is refused/flagged as today.
- Auto-approve window (off by default; up to 7 days): never for a duplicate picture, a blocked customer, a closed order.
- Confirmed by the bank's SMS (off by default): ForApp (https://github.com/erfjab/forapp) posts each SMS to
  `/pay/deposit/<public id>` with the bot's own key; Rikhtam the same through its signed webhook. While on, a card
  payment asks price + 1..999 toman, a sum no live or recent (3 days) payment of this bot asks; approved only when exactly
  one open payment has that sum, the SMS is a recognised deposit, not older than the payment nor 3 days. Everything else
  is listed «واریز بدون پرداخت» and an admin attaches it. The same SMS counts once. Never a guess.
- Top-ups may use every method but the wallet.

## Online gateways
Contract: `payments/gateway` (`Gateway`, `Verdict`). Drivers know HTTP only; the engine knows money.
Zarinpal, Zibal (move uploader's), NextPay, BitPay.ir, Vandar, PayPing, AqayePardakht, NOWPayments, Bluepal, AtlasPay,
AbanGateway, CubePay, Variza, Rialit, Rikhtam crypto. Each has: the form fields (kit draws it from the driver's
description), notes, limits, sandbox when it exists, a stand-in server for tests, and the link of the document it follows.
Engine rules (from the reference, all required):
- A callback or return only makes us ASK the gateway; its content is never proof. Only a webhook signed with the
  method's own secret may count where the gateway answers no question (Variza).
- Paid = the gateway says so for THIS order id and THIS amount. Anything else is «held for the owner»: no delivery, no
  second page, the customer is told not to pay again, the owner sees why. Unknown answer = nothing changes, ask again.
- One page per payment; a second press shows the same page; a new one only after asking about the old one.
- Asked every 3 minutes while the page is open, then every 15 minutes for 2 hours (money in but not settled: 48 h).
  Gateways that give money back unless verified (NextPay, PayPing 10 min; Vandar 20 min) are asked at the fast pace past
  the page's end. Leader-safe and restart-safe: the schedule is in the database.
- Late money for a closed order goes to the customer's wallet and both are told. No money is lost, none is credited twice.
- A payment opened under other credentials or in test mode is never settled by the present ones.
- Money in rial/toman is never mixed: the engine speaks toman (IRT), each driver converts at its own door, with a test.
- NOWPayments asks in USD: the rate comes from the owner's fixed number or the platform's baseProg price; no fresh rate =
  the method is not offered.
- Requests go through `kit/outgoing` (the edge) like the panels' do; the panel shows the address to give the gateway.
- Never logged or returned: keys, tokens, full card numbers, page urls with secrets. Panel shows only «ثبت شده».

## Where the owner decides
- Panel page «روش‌های پرداخت» (webkit, one page for all bots): list with switch and drag order, state line («آماده»,
  «کلید ندارد», «همهٔ کارت‌ها پر شده»), form per kind, cards, access, «آزمایش اتصال» (never moves money).
- «پرداخت‌ها»: tabs in review / held / paid / failed / waiting, search by tracking code, card used, reason, ask the
  gateway now, approve, reject, attach a deposit. «واریزهای پیامکی».
- In the bot: the admins' receipt message as today plus held and unmatched-deposit messages.
- kit/features: one switch per capability: online gateways, SMS confirmation, auto-approve. Methods carry their own.
  Everything new is OFF until the owner turns it on; what worked before keeps working.

## Public routes (one mux part in kit, mounted by each bot on its public address; edge closed list extended)
`GET|POST /pay/r/{token}` return page · `POST /pay/h/{kind}/{public id}` gateway webhook · `POST /pay/deposit/{public id}`.
Ids are random tokens, not row numbers; body ≤ 64 KB; rate limited; the old uploader route `/pay/cb/{id}` keeps answering.
Without a public address only methods that need none are offered, and the panel says so.

## Order of work
P1 engine + store + methods + card rotation + SMS + jobs + HTTP (kit/payments). P2 drivers (kit/payments/gateway/*).
P3 webkit pages. P4 vpn and uploader move onto it: their own copies are deleted, their tests stay green, their mini app /
API keep their shapes. P5 promo
sells advertising (`products/promo/SPEC-SALES.md`), and the skeleton for new bots has the module mounted, everything off.
guardian and member get NO payments at all, neither page nor switch (owner, 2026-12-27: «ربات محافظ هیچ چیزی، ربات ممبر هم
هیچ چیزی، ربات تبلیغات میتونه تبلیغات بخرن»). P6 release.

## Done means
Races (two admins, two callbacks, callback + job + button, last room of a card, same sum), replay of an SMS, wrong
amount, wrong order id, changed key, test page on a live method, rollback to the previous version, another instance's ids,
forged webhook: each has a test. Every driver runs against its stand-in. dupguard and int4guard green. A real payment on a
real gateway is NOT tested by us; the panel tells the owner to make one small payment first.
