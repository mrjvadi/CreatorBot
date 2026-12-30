# Automatic TON deposits (ADR)

Status: built and verified against a fake TON API (devstack E2E step 11) and a
read-only call to the real testnet API (decoder shape). Not run against a real
deposit on testnet or mainnet. Updated 2026-11-01: credits now come from
`chain:ton` and a reconciler checks the address balance (section 13).

A customer tops up their wallet by sending TON to the platform's deposit
address with a comment. Until now an operator had to open the request and click
approve. This watcher approves it by itself, through the same code path the
operator's click uses.

## 1. What happens today (read from the code)

1. The customer asks for a top-up: `svc.v1.creator.topup`
   (`creator/internal/api/api.go` `Topup`). Creator inserts a row in `topups`
   (state `pending`) and the panel shows the deposit address
   (`TON_DEPOSIT_ADDRESS` in paneld) plus the memo.
2. An operator approves: `svc.v1.creator.admin.topup.decide`
   (`AdminTopupDecide`). It reads the request, and for an approval calls
   `wallet.Transfer(key = "topup:<id>", from = TREASURY_ACCOUNT, to = the user, amount = the REQUESTED amount, reason "topup")`
   and only then `DecideTopup` (pending -> approved, guarded `where state = 'pending'`).
3. Walletd turns the transfer into a double-entry posting: the treasury account
   (`system:treasury:TON`, `AllowNegative`, opened in
   `wallet/cmd/walletd/main.go` `ensureSystemAccounts`) is debited and the
   user's account credited. **This is how it worked when the watcher was first
   built (an unbacked mint); section 13 replaces it for TON top-ups: the source
   is now `chain:ton`.**
4. Idempotency is two layers: the wallet's idempotency key `topup:<id>` (a
   second credit with the same key is a replay) and the guarded state update. A
   crash between the credit and the decision leaves `pending`; the retry credits
   again with the same key, which the wallet replays, and then records.

**The watcher reuses step 2 exactly.** The body of `AdminTopupDecide` after the
operator check moved into `API.settleTopup`; `AdminTopupDecide` and the new
`API.ApproveTopup` both call it. There is no second place that credits.

**The claim step (migration 0011).** The original order, credit then decide, had a
race: an operator rejecting the same request between the two calls won the
second one and left a request `rejected` that the user had been paid for. The
watcher makes that window real. Approval is now three steps:

1. `ClaimTopup`: guarded `pending -> crediting`. From here a reject is refused
   (`failed_precondition`, reason `crediting`; `DecideTopup(reject)` only matches
   `pending`).
2. `wallet.Transfer` with the same key `topup:<id>`.
3. `DecideTopup(approve)`: `crediting -> approved`.

A request left in `crediting` by a crash is finished by repeating the call: an
operator's approve click, `ApproveTopup`, and the watcher's resume pass at the
start of every poll (it re-drives every `pending_credit` deposit). If the wallet
refuses for good (invalid_argument, failed_precondition, permission_denied, ...)
the claim is given back (`ReleaseTopup`: `pending` plus a note), the deposit is
recorded `wallet_refused`, and an error is logged; if the wallet merely does not
answer, the request stays `crediting` and the call is retried. `crediting` is
shown as pending («در حال واریز») in the operator list, stats and the customer's
history. Migration 0011 does not edit 0009/0010 (the devstack had applied them).

## 2. Research (sources)

Checked 2026-11-01. "Verified" means I ran it against the live service.

| Topic | Finding | Source |
|---|---|---|
| Deposit pattern | One service address; give each payer a unique code; payer writes it in the transfer comment; poll the account's transactions and match the comment. Record the last processed `lt` + hash to resume after a restart without reprocessing or double credit. | docs.ton.org payments processing: <https://docs.ton.org/v3/guidelines/dapps/asset-processing/payments-processing> (the page itself did not load from this machine; I read it through a mirror and the docs' own example PRs: <https://github.com/ton-org/docs-examples/pull/7>, <https://github.com/ton-org/docs/pull/1101>) |
| Bounced / failed | The docs' example validator requires an inbound message that has a source address (so external and outgoing-only transactions are skipped) and refuses bounced messages; its tests cover a bounced transaction and a duplicate hash. A transfer whose attached value is too small to run the receiver's code can succeed on chain yet do nothing (`cskip_no_gas`). | same PRs / mirror |
| toncenter API v3 | `GET /api/v3/transactions` with `account` (raw, base64 or base64url), `start_lt` (`lt >= start_lt`, inclusive), `end_lt`, `limit`, `offset`, `sort=asc|desc`. Transaction: `hash` (base64), `lt` (string), `now`, `finality`, `description.aborted`, `description.compute_ph.success`, `in_msg`. Message: `source` (null for external), `destination`, `value` (nanoton, string), `bounce`, `bounced`, `opcode`, `message_content.decoded`. | Swagger: <https://testnet.toncenter.com/api/v3/index.html> (`doc.json`). Verified live against testnet: a text comment arrives as `message_content.decoded = {"type":"text_comment","comment":"..."}` with `in_msg.opcode = "0x00000000"`; `finality` was `finalized` on every row of a 1000-row page. |
| Text comment | A text comment is an internal message body with op `0x00000000` followed by UTF-8 text. The v3 indexer decodes it; the watcher trusts only that decoded field and treats anything else (binary body, encrypted comment, other opcode) as "no memo". It does not parse the BOC itself. | docs mirror above; verified decoded shape on testnet |
| v2 API | `getTransactions` pages by `lt` + `hash` of the oldest returned row (walks backwards, newest first). Harder to use as a forward cursor than v3's `start_lt` + `sort=asc`, so v3 was chosen. | toncenter v2: <https://toncenter.com/api/v2/> |
| tonapi.io | `GET /v2/blockchain/accounts/{id}/transactions` returns hex hashes and numeric `lt`, works without a key (verified: HTTP 200). Equivalent in capability; kept out to stay on one provider. The `Source` interface lets a second provider be added. | <https://docs.tonapi.io/> |
| Rate limits | Without an API key toncenter allows about 1 request per second, on mainnet and testnet separately; over the limit it answers 429 and the docs say to stop, wait a few seconds and use exponential backoff. A key goes in the `X-API-Key` header or `api_key` query parameter. | <https://docs.ton.org/ecosystem/api/toncenter/rate-limit>, <https://docs.ton.org/ecosystem/api/toncenter/v2-authentication> (read through search results; one copy of the page lists 10 rps for a free key, another 1 rps. I rely only on the 1 rps keyless figure). |
| Testnet | `https://testnet.toncenter.com/api/v3` and `/api/v2`; a testnet user-friendly address carries the testnet flag (tag bit `0x80`, so it starts `kQ`/`0Q`). | <https://docs.ton.org/ecosystem/api/toncenter/rate-limit>; address format: <https://docs.ton.org/v3/documentation/smart-contracts/addresses> |
| Finality | Older docs: final after one masterchain confirmation, about 5 s. Current docs (Catchain 2.0, mainnet): about 0.4 s blocks, shard block committed to the masterchain in about 0.8 s, and an explicit `finality` of `confirmed` (in a candidate shard block, rollback unlikely but possible) or `finalized` (committed to the masterchain, will not change). Balance-critical flows should wait for `finalized`. | <https://docs.ton.org/llms/subsecond/content.md>, <https://docs.ton.org/api/streaming/overview> |

## 3. Decision: where it runs

Options: (a) goroutine in walletd, (b) goroutine in creatord, (c) a new
`tonwatchd` with its own NATS role.

**Chosen: (b), a goroutine in creatord** (`creator/internal/tonwatch`, wired in
`creator/cmd/creatord/tonwatch.go`).

- The watcher needs three things: read `topups` (by memo), write its own
  cursor/dedupe rows, and approve. All three are creator's already. Creator owns
  `topups` and already holds the only authority involved (a keyed
  `wallet.transfer` from the treasury). In-process, the watcher gains no NATS
  right at all, so `platform-nats/roles.go` is unchanged.
- (c) would need an operator identity (the right to approve any top-up), a
  Postgres role or new creator subjects to keep a cursor and the unmatched list,
  and subjects for lookup by memo. That is the same power as (b) plus a new
  credential and a wider NATS surface, for no gain.
- (a) would give walletd an outbound internet client and a dependency on
  creator's data. The wallet must stay a closed ledger that knows nothing about
  chains; that is why `wallet/` has no code change here, only this document.
- Cost of (b): creatord now makes outbound HTTPS to one configured URL. The
  call is a GET with a bounded response (8 MiB cap), 20 s timeout, no redirects
  to other schemes beyond Go's defaults, and the API key is never logged.
  Several creatord replicas are safe: see exactly-once.

Switching it off is configuration (`TON_DEPOSIT_ADDRESS` empty).

## 4. Memo

**Format (migration 0016, 2026-11-07).** The payer writes `TP-` plus 8 characters
of Crockford base32 (alphabet `0123456789ABCDEFGHJKMNPQRSTVWXYZ`, no I, L, O, U),
e.g. `TP-7K3Q9MXA` (40 bits from `crypto/rand`). It was `TP-<uuid v4>` (36
characters, too long to type into a wallet). `topups.memo` stores the canonical
form (`TP-` + 8 upper-case); a draw that hits the unique index `topups_memo` is
redrawn (6 attempts). The check constraint `topups_memo_shape` accepts the short
canonical form or the old uuid form, so rows made before 0016 are untouched.
Because only the canonical spelling can be stored (one character per Crockford
equivalence class), two pending top-ups can never share a normalised code; the
existing unique index is enough. 40 bits is guessable only by brute force
against a payer who gains nothing: paying another customer's top-up credits that
customer with real money.

**Matching** (`creator/internal/tonwatch/memo.go`). `Normalize` upper-cases,
maps `O`->`0` and `I`/`L`->`1`, and drops every non-alphanumeric character
(spaces, `-`, `_`, punctuation). `Candidates(comment)` takes the normalised
comment and returns every 8-character window made only of alphabet characters
(at most 32, windows right after a `TP` first), as `TP-XXXXXXXX`. So the code
is found with lower case, spaces or dashes inside it, a missing `TP-` prefix,
`TP7K3Q9MXA`, and any text around it. The watcher looks each candidate up; wrong
windows match no top-up. If two different top-ups are named in one comment the
deposit is `unknown_memo` (ambiguous), never credited.

**Legacy.** `ParseMemo` is unchanged: a comment that is exactly one `TP-<uuid>`
(any case, optional dash) is looked up first, exactly as before, for top-ups
still pending with an old memo. Text around an old uuid memo is still an unknown
memo. Unknown means recorded for the operator, never credited.

## 5. Matching rules

For each transaction after the cursor, in order:

| Condition | Outcome (`ton_deposits.outcome`) | Money |
|---|---|---|
| No inbound message, external source, or zero value (our own outgoing, tick-tock) | no row | none |
| Destination is not the deposit account (compared as raw `wc:hash`, so `EQ..`/`UQ..`/`kQ..`/raw all match) | no row | none |
| `in_msg.bounced` | `bounced` | never |
| `aborted` or compute phase failed | `aborted` | never |
| No text comment, or empty | `no_memo` | never |
| Comment is not a well-formed memo, or no top-up has it | `unknown_memo` | never |
| Top-up is not `pending` (approved or rejected) | `already_decided` | never |
| Top-up asset is not TON | `wrong_asset` | never |
| Transfer is older than the request (minus 2 min skew) | `predates_request` | never |
| Received < requested | `underpaid`; the pending request gets a note | never |
| Received >= requested | `credited` | the REQUESTED amount |
| Wallet refuses the credit for good | `wallet_refused`; request back to `pending` with a note | never |

**Amount credited: the requested amount, not the received amount.** The
existing approve path credits `topups.amount` (what the customer asked for and
what the operator sees). Crediting the received amount would need a second
credit path or a mutation of the request, which is what the task forbids. On an
overpayment the excess is not credited; it is written to the request's note and
to `ton_deposits.detail` for the operator to refund or credit by hand. The
panel tells the customer to send the exact amount.

Never trust the comment for the amount: the amount is always the chain's
`in_msg.value`, and the credited sum comes from our own row.

The comparison uses `in_msg.value`, the nanoton attached to the message. The
receiving wallet's gas comes out of the receiver's balance, not out of this
figure; for a customer paying from their own wallet the number they control is
what we compare.

Unmatched list for the operator: `select * from ton_deposits where outcome <>
'credited' order by lt;` (partial index `ton_deposits_unmatched`). An underpaid
request also shows `ton: underpaid, received X of Y nanoton in tx <hash>` in its
note. There is no UI change except that the wallet page and its history row show
`topup.memo` instead of `TP-<id>`; operator search (`TopupsRequest.Query`) also
matches the memo. The unmatched-deposits admin list was added later (section 13.6).

## 6. Exactly-once

- **Key:** the transaction hash (normalised to 64 lower-case hex from
  toncenter's base64), primary key of `ton_deposits`.
- **Claim before pay.** For a clean match the watcher inserts the row with
  `pending_credit`, then approves, then resolves the row to `credited`. A partial
  unique index (`ton_deposits_one_credit_per_topup`) lets at most one
  `credited`/`pending_credit` row exist per top-up, so two transactions can
  never both be paying one request; the second is `already_decided`.
- **Crash between claim and credit, or credit and decision:** the row is still
  `pending_credit`; the next poll sees the existing row and resumes. The wallet
  replays the keyed transfer (`topup:<id>`), `DecideTopup` is guarded, and if the
  decision was already stored by us (`decided_by = tonwatch` and the note holds
  the hash) the row is just resolved.
- **Cursor:** `ton_cursor(account, lt, tx_hash)`, advanced only after a
  transaction is fully handled, never backwards (`where ton_cursor.lt <
  excluded.lt`). Polling asks `start_lt = cursor.lt + 1`, `sort=asc`, `limit=100`
  and walks pages. A lost cursor only costs a replay, which the hash rows turn
  into no-ops (tested).
- **Replicas:** two creatord replicas polling at once both try to claim; the
  insert and the unique index decide, the wallet key backstops.

## 7. Finality

A transaction is acted on only when all hold:

1. the API reports `finality = "finalized"` (or does not report finality at
   all, as v2/tonapi do), and
2. it is at least `TON_CONFIRM_AFTER` old (default **30 s**; `tx.now` vs our
   clock), which covers indexer lag and clock skew and is far above the
   sub-second finality of current mainnet.

The cursor is a single position, so a non-final transaction stops the scan:
nothing behind it is processed, and it is retried next poll. If it is still not
final after one hour the watcher records it as `not_final`, skips it and logs a
warning, so one stuck row cannot block every later payment.

## 8. Configuration (creatord environment)

| Variable | Default | Meaning |
|---|---|---|
| `TON_DEPOSIT_ADDRESS` | empty = watcher off | The deposit account, raw or user-friendly. Must be the same address paneld shows. |
| `TON_NETWORK` | `mainnet` | `mainnet` or `testnet`. A friendly address with the other network's flag is refused at startup. |
| `TON_API_BASE` | toncenter v3 for the network | Any toncenter-v3-compatible server (also the devstack fake). |
| `TON_API_KEY` | none | Optional, sent as `X-API-Key`; never logged. A key is advisable in production. |
| `TON_POLL_INTERVAL` | `15s` (min `2s`) | Far below the keyless 1 rps limit. |
| `TON_CONFIRM_AFTER` | `30s` | See finality. `0` allowed for tests. |
| `TON_RECONCILE_INTERVAL` | `10m` (min `2s`; `0` = off) | Section 13. Runs only when the watcher is on. |
| `TON_RECONCILE_BASE_TOLERANCE` | `50000000` | Nanoton allowed as a gap whatever the history. |
| `TON_RECONCILE_FEE_PER_DEPOSIT` | `10000000` | Nanoton of fee allowance per deposit row. |

## 9. Failure modes

- **API down / 5xx / timeout / 429:** the poll fails, nothing is recorded, the
  cursor stays. The wait doubles from the poll interval up to 5 minutes with up
  to 20% jitter; a 429 waits at least the `Retry-After` the server sent. The
  first good poll resets it. (tested)
- **Garbage JSON, bad lt/value/hash:** the poll fails loudly and retries; it does
  not skip the row.
- **Reorg / non-final:** see finality. A `bounced` or `aborted` transaction is
  never credited, even if it looks final.
- **Duplicates:** same hash across restarts, lost cursor, replicas: no-ops by the
  hash row. Two different payments for one request: second is `already_decided`.
- **Wallet refuses the credit:** the row stays `pending_credit`, the request
  stays `pending`, the poll returns the error and the cursor does not advance;
  retried each poll.
- **API returns older rows than `start_lt`:** ignored (never move backwards).
- **Creator DB down:** the poll fails before touching anything.
- **Provider lies about a payment:** a hostile or compromised indexer could invent
  a transfer and mint money. That is the trust assumption of any indexer
  based design; mitigations are: use your own indexer or a key-authenticated
  provider, keep `TON_API_BASE` https, and reconcile the ledger against the real
  address balance (built: section 13; it detects a ledger that owes more than
  the chain holds, but a lying indexer lies to the reconciler too, so it does not
  replace a second, independent provider).

## 10. Security

- The destination is verified for every row (`ParseAddress` on both sides:
  raw `wc:hex` and friendly base64/base64url with CRC16 and tag checks), not
  only by trusting the `account=` filter.
- The memo is a 40-bit random code (was a 122-bit uuid; see section 4); the amount is read from the chain, never from
  the comment.
- Bounced, aborted and non-TON requests never credit.
- The API key is never logged and is scrubbed from transport errors.
- No new NATS role (the later operator list added one subject, section 13.6); no new dependency (stdlib HTTP, hand-written
  address/CRC16, since TON libraries would be far larger than the 30 lines
  needed).

## 11. Files

- `creator/internal/tonwatch/` (address, memo, source, watcher, pgledger, reconcile and tests)
- `creator/internal/store/tondeposits.go`, `console.go` (memo, `TopupByMemo`, memo search)
- `creator/migrations/0009_ton_deposits.sql`, `0010_topup_memo.sql`, `0011_topup_crediting.sql`, `0012_ton_reconcile.sql`, `0016_topup_short_memo.sql`
- `creator/internal/api/api.go` (`settleTopup`, `ApproveTopup`), `view.go`
- `creator/cmd/creatord/tonwatch.go`, `config.go`, `main.go`
- `platform-contracts/creator/v1/creator.go` (`Topup.Memo`)
- `panel/web/src/api.ts`, `pages/Wallet.tsx` (show the memo)
- `devstack/cmd/faketon`, `devstack/cmd/e2e/ton.go`, compose, `up.sh`, `e2e.sh`

## 12. Not verified

- A real transfer on testnet or mainnet. The decoder was checked against a real
  testnet page (opt-in test `TONWATCH_LIVE=1`), the rest against the fake.
- Behaviour of real wallets' comments (some add whitespace; unicode lookalikes
  are rejected by design).
- Encrypted comments and binary payloads are treated as "no memo".
- The reconciler against a real address with a real fee history: the tolerance
  figures are generous estimates, not measurements. The balance endpoint shape
  was checked live on testnet; a deposit-by-deposit reconciliation (balance at the
  cursor's lt) was not built.
- Toncenter's keyless rate limit in practice, and its behaviour on very long
  address histories at first start (a fresh deployment reads the whole history
  once, 100 rows per request).

## 13. Backing the credit and reconciling (2026-11-01)

### 13.1 The problem

Section 1 credited a TON top-up out of `system:treasury:TON`, which may go
negative. A negative-capable account that the watcher draws on when an indexer
says "money arrived" is a mint: nothing in the ledger tied the credited TON to
TON that really sits at the deposit address. Two changes fix that: the source of
the credit is the external account `chain:ton`, and a reconciler compares what
the ledger took from `chain:ton` with what the address really holds.

### 13.2 Research (checked 2026-11-01)

| Topic | Finding | Source |
|---|---|---|
| Balance, toncenter v3 | `GET /api/v3/addressInformation?address=<any form>&use_v2=false` answers `balance` (nanoton, string), `last_transaction_lt`, `last_transaction_hash`, `status` (`active`, `uninit`, `nonexist`, `frozen`). `use_v2=false` reads it from the v3 indexer's own database instead of proxying v2 ("Use method from api/v2. Not recommended" in the Swagger). `GET /api/v3/accountStates?address=` returns the same plus `account_state_hash`. Verified live against testnet (balance `289980055`, `last_transaction_lt` present). | Swagger `doc.json`: <https://testnet.toncenter.com/api/v3/index.html> |
| Balance, toncenter v2 | `GET /api/v2/getAddressBalance?address=` answers `{"ok":true,"result":"<nanoton>"}` (verified live). | <https://toncenter.com/api/v2/> |
| Balance at a known state | v2 `getAddressInformation` (and `getAddressBalance`) accept a masterchain `seqno`: the account state as of that block. Verified: with a `seqno` the node answers `LITE_SERVER_NOTREADY ... seqno not in db` on the public endpoint, i.e. it needs an archival node. v3 has no state-at-block parameter on `addressInformation`; its `transactions` list takes `mc_seqno`, `start_lt`/`end_lt`. The practical way to pin the state on v3 is the `last_transaction_lt` that comes with the balance: the balance includes every transaction up to that lt and none after. | toncenter v2 docs (above); live call 2026-11-01 |
| Balance, tonapi | `GET /v2/accounts/{account_id}` (`balance`, `last_activity`, `status`); `GET /v2/blockchain/accounts/{account_id}` "low-level information taken directly from the blockchain"; `GET /v2/accounts/{account_id}/diff?start_date&end_date` "account's balance change" in a time window. No key was needed for the plain call (verified). | OpenAPI: <https://github.com/tonkeeper/opentonapi/blob/master/api/openapi.yml>, <https://docs.tonapi.io/> |
| Reconciliation practice | An internal ledger is compared against what the outside system reports, **at the same point in time** (cut-off aligned), per asset and per wallet; the variance is shown and investigated. Every movement through the account must be in the ledger or the two sides cannot agree. Modern Treasury calls the pair a ledger account linked to an internal (bank) account and shows the variance on a reconciliation overview. | Modern Treasury: <https://docs.moderntreasury.com/ledgers/docs/account-reconciliation>, <https://docs.moderntreasury.com/ledgers/docs/balances-used-in-account-reconciliation> |
| Exchanges | Customer balances are database entries; the exchange compares total on-chain holdings with total liabilities (proof of reserves). The liabilities side is the part that matters: assets alone prove nothing. Practitioners describe a roll-forward (opening + inflows - outflows = closing) per asset and chain, with the attestation timestamp, the last included block height and the ledger cut-off aligned, and continuous rather than monthly reconciliation. Secondary sources only; the structure, not any figure, is what I used. | <https://www.elliptic.co/corpus/gen-3429/analytical-procedures-finance-auditing/substantive-analytical-procedures-for-crypto-asset-balances-and-on-chain-reserve-attestations.html>, <https://bitcoinmagazine.com/?p=11427> (Kraken liabilities-side audit), <https://cryptoslate.com/kraken-coinbase-and-gate-io-publish-proof-of-reserves-with-liabilities/> |

### 13.3 Ledger: which account a top-up is credited from

| Top-up | Credited from | Why |
|---|---|---|
| Found on chain by the watcher | `external:ton` (account `chain:ton`) | The money arrived; `chain:ton` goes down by exactly what was credited. |
| TON, method `ton`, approved by an operator | `external:ton` | The operator is only matching a transfer that is on chain. |
| Anything else (method `card`, `manual`, ... or a non-TON asset) | `system:treasury` (unchanged) | No chain money stands behind it. |

`external:ton` is the wallet party for `chain:ton` (`walletapi.AccountFor`: an
external party is named by its asset, `external:ton` + TON = `chain:ton`; for any
other asset it names an account that is never opened). The default
`DEBIT_POLICY` now reads `creator=user:*,system:treasury,external:ton;...`
(`wallet/internal/auth/debit.go`, its tests and `wallet/README.md`). An external
party may only be a **source**: as a transfer destination, payer, payee or hold
it is refused (`invalid_argument`, reason `external_party_not_allowed`), because
a transfer to `chain:ton` would remove a user's money from the ledger with
nothing leaving the chain (and would hide a shortfall). The one exception is the
withdrawal path (13.4), which posts there only after an operator confirms the
TON was really sent.

**Where the choice lives.** The source is a function of the top-up row (method,
asset) and of who calls (the watcher always means "chain"), and it is stored
once, at the claim: `topups.source_account` (migration 0012), written by
`ClaimTopup(id, source)` as `coalesce(source_account, $source)`. `settleTopup`
then reads the stored value on every retry. So:

- a crash after the claim and a retry by a different approver (watcher after an
  operator, or the reverse) uses the account the claim chose;
- a claim made before migration 0012 has no value and is credited from the
  treasury, as it was;
- the wallet key stays `topup:<id>`. A replay with that key returns the first
  posting whatever `from` the second call names (the payer checks the key before
  it plans), so even a bug here could not credit twice;
- `chain` is only used for TON top-ups; a non-TON top-up always falls back to the
  treasury.

The key `topup:<id>` did not need to change.

### 13.4 Withdrawals

Built 2026-11-06; the full design, state machine and postings are in
`WITHDRAW.md`. What matters for this section:

- A withdrawal is a request plus an operator's approval. The operator first
  **claims** it (`pending → processing`, "start payout"; from then on the user
  can no longer cancel, which closes a double payout), sends the TON by hand and
  approves with the transaction hash (approve works only from `processing`); **nothing in this code
  sends on-chain and no key exists on any server.**
- On approve, the wallet posts `hold -amount`, **`chain:ton +(amount - fee)`**,
  `system:revenue +fee`. `chain:ton` moves toward zero, so
  `credited = -balance(chain:ton)` is now the **net**: deposits less approved
  payouts. It is the figure the deposit address should hold, give or take
  network fees.
- `chain:ton` is still refused as a destination for `transfer`, `pay`, `hold`
  and `capture` (`external_party_not_allowed`). Only the withdrawal path posts
  there, and migration 0005 makes the database enforce it: a positive entry on
  an external account is accepted only as the exact payout (`amount - fee`) of a
  withdrawal marked `sent` in the same transaction.

**Sweeps.** Moving TON from the deposit address to cold storage is a withdrawal
of the platform's money that the ledger does not know about. It looks like a
shortfall to the reconciler. Until sweeps are recorded in the ledger (or the
address is left alone), a sweep will be flagged: that is why the threshold is
logged at error level for a person to read, not acted on automatically.

### 13.5 The reconciler

`creator/internal/tonwatch/reconcile.go`, started next to the watcher in
`creator/cmd/creatord/tonwatch.go` only when the watcher is on, in its own
goroutine. A failure, a hang (30 s timeout per run) or a panic is contained and
logged; it shares nothing with `Watcher.Poll` but the database.

Every `TON_RECONCILE_INTERVAL` (10 minutes) it reads, **in this order**:

1. credited = `-balance(external:ton)` through `svc.v1.wallet.balance` (the
   permission creator already has);
2. the deposit table: row count, and `unmatched` = the sum of rows not credited
   (including `pending_credit`, whose money is on chain while the ledger catches
   up) plus the excess of overpaid credited rows;
3. the watcher's cursor lt;
4. the chain: `addressInformation` -> balance and `last_transaction_lt`.

Chain last, so that a deposit landing between the reads only makes the chain
larger (harmless). Read the other way round, a deposit credited between the two
reads would look like money the chain does not hold.

**Withdrawals (2026-11-06).** Three changes, all in `reconcile.go`:

1. Before anything else it reads the wallet's withdrawal totals
   (`svc.v1.wallet.admin.withdraw.totals`: pending payout, sent count, sent
   payout. "Pending" is pending **plus processing**: a claimed payout may
   already be on chain, so it stays in the in-flight allowance until approved; creator's role may publish that one admin subject and no other).
2. `tolerance = BASE + FEE x (deposit rows + approved payouts)`: each payout
   costs the operator's wallet a network fee the ledger does not record.
3. The shortfall verdict is `credited - onchain - pending_payout > tolerance`.
   The operator claims, sends, then approves, so while a request is pending
   the chain is lower than the ledger by its payout, and that is not a loss.
   A payout made with **no request behind it** is not covered and still raises
   `shortfall`. Residual: an unrecorded payout up to the size of the pending
   requests stays hidden until they are approved.

If the totals cannot be read the run continues with no allowance (more alarms,
never fewer) and says so in `detail`. If `chain:ton` is positive the reconciler
no longer calls it a ledger bug when the sent payouts explain it (deposits =
`credited + sent` is not negative); it logs `TON PAID OUT EXCEEDS TON RECEIVED`
at error level and adds it to `detail`. That is the card/manual top-up risk in
13.7, made visible.

Assumption: the operator pays from the deposit address. If they pay from
another wallet the address does not go down and the reconciler reports a
`surplus` equal to the approved payouts (warn).

Verdict (`tolerance = BASE + FEE_PER_DEPOSIT x rows`; defaults 0.05 TON and 0.01
TON; real gas for a wallet receiving a transfer is far smaller, the allowance is
deliberately generous and scales with the history):

| Condition | Status | Log |
|---|---|---|
| `credited - onchain > tolerance` | `shortfall` | **error** |
| `onchain - credited - unmatched > tolerance` and the chain has a transaction past the watcher's cursor | `lagging` | info |
| `onchain - credited - unmatched > tolerance` | `surplus` | warn |
| otherwise | `ok` | none |
| could not compare | `error` (stored with the reason) | warn |

The dangerous direction is judged on `credited - onchain` alone, not on the
difference after unmatched deposits. Reason: an operator who credits a
deposit by hand (a `no_memo` payment matched to a request) makes the same TON
count twice in `credited + unmatched`; subtracting `unmatched` there could hide
real shortfalls or invent them. The comparison "does the chain hold at least what
the ledger drew from it" is exact whatever the unmatched list says. The
difference `onchain - credited - unmatched` is shown to the operator as the
"unexplained" figure and decides only `surplus`.

Each run is one row in `ton_reconciliations` (migration 0012; rows older than 30
days are deleted on insert). The operator sees the last one on the unmatched
deposits tab: "on-chain X, credited Y, unmatched Z, difference D", warn tone
for `surplus` and `error`, danger for `shortfall`, info for `lagging`.

### 13.6 Operator list of unmatched deposits

`svc.v1.creator.admin.deposits` (`creatorv1.DepositsRequest` -> `DepositList{Items,
Total, Reconcile, Watching}`), operator-only like the other admin subjects, added
to the console's subject list in `platform-nats/roles.go` (panel may ask, nobody
else); paneld route `GET /api/admin/deposits?status=&q=&limit=&offset=`; UI: the
«واریزهای تطبیق‌نیافته» tab on the operator top-ups page. Read only: no
"credit this deposit" action. The operator settles a case by approving the
matching request (the deposit table is the evidence) or contacting the payer.

### 13.7 What remains

- `system:treasury:TON` stays negative-capable: card and manual top-ups still mint
  from it, and so does an operator who approves a non-`ton`-method request. It
  can be made non-negative only after those have a backing account of their own
  (a card processor's settlement account, say) and the existing negative balance
  is covered.
- Credits made by the watcher BEFORE this change came from the treasury, so on a
  database that already has them the reconciler reports a `surplus` equal to
  those credits (the chain holds money the `chain:ton` account never drew).
  Harmless, and it explains itself; a fresh stack has none.
- The reconciler trusts the same indexer as the watcher (section 9). A second,
  independent balance provider would close that.
- An operator approving a `ton`-method request with no deposit at all draws on
  `chain:ton` and is caught by the reconciler as a `shortfall`, not prevented.
- **Known risk, not solved: withdrawing minted balance.** Card and manual
  top-ups credit from `system:treasury:TON`, which has no on-chain backing. A
  user holding such a balance can request a withdrawal, and an approved
  withdrawal turns it into real TON leaving the operator's wallet. The wallet
  does not tell minted from deposited TON apart and this was deliberately not
  attempted. What covers it is the operator's approval: they decide, per
  request, whether the money is real. The reconciler shows the aggregate effect
  (`PAID OUT EXCEEDS RECEIVED`, 13.5) but does not stop it.
