# aigate — the platform's AI service

A rented bot asks for a chat completion; the owner of that bot pays for it from their wallet. Spec:
`SPEC.md`. Contract: `platform-contracts/ai/v1`. NATS role: `aigate` (`platform-nats/roles.go`).

## Subjects

| Subject | Who asks | What |
|---|---|---|
| `svc.v1.ai.chat` | product | one completion; `ChatTimeout` 90 s, idempotent by `(instance, key)` |
| `svc.v1.ai.status` | product | on/off, balance state, price per alias, today and this month |
| `svc.v1.ai.owner.status`, `.owner.set` | panel | the owner's switch, daily limit, instance key |
| `svc.v1.ai.admin.models`, `.model.save` | panel | aliases: upstream, model, price table, output cap |
| `svc.v1.ai.admin.settings`, `.settings.save` | panel | global switch, markup, rate and its TTL, ceiling, rate limit |
| `svc.v1.ai.admin.usage` | panel | use by customer, the platform's losses, ledger mismatches |

aigate itself publishes `svc.v1.creator.instance` and `svc.v1.wallet.{balance,hold,capture,release}`.

## Who is asking, who pays

The product NATS role is shared by every product container, so an instance id alone proves nothing.
`owner.set` (panel only; aigate asks creator whether that user owns the instance) issues a random
**instance key**, returned once; only its SHA-256 is stored. `chat` and `status` must carry it. The
payer is whatever creator says owns the instance at the time of the call. Delivering the key to the
bot is the panel's job and keeping it is the bot's (A3).

The main panel (`panel/internal/hub/ai.go`, `ai_owner.go`) switches a bot on by asking `owner.set`
with `new_key` and sending `PUT <admin url>/api/ai-key` `{"key": "…"}` with the owner's signed panel
identity; the bot answers 200 or 204. Any other answer, a redirect or no answer switches AI back off.

## Money flow

1. Price of a call = upstream cost (USD) × markup ÷ TON rate, integer nano-TON, rounded up.
2. Before the call the largest possible price (request bytes as input tokens + the output cap) is
   reserved, atomically with the idempotency key, the per-minute limit, the platform's daily USD
   ceiling and the owner's daily limit, inside a wallet **hold**. Holds are opened in steps
   (`AIGATE_HOLD_STEP_NANO`), or for exactly the need when the balance is below a step. No hold, no
   upstream call (`insufficient_balance`).
3. The answer is sent first and recorded as charged after that. A crash, a reply that could not be
   sent, or one that is too late for the caller charges nothing; the upstream spend is a `lost` row in
   the ledger. After 3 minutes a key left pending is booked as lost at the reserved maximum.
4. A hold is captured for what was used, once, when it cannot take the next call or when it is
   `AIGATE_HOLD_MAX_AGE` old; the rest returns in the same wallet posting. A hold nothing used is
   released. Wallet holds themselves never expire.
5. A sweep every 30 s also checks that every hold's captured amount equals its ledger rows.

What the upstream cost is:
- `openrouter`: its `usage.cost` (1 credit = 1 USD), with `provider.max_price` set to the table's
  prices. Without a cost field, the table × token counts.
- `compatible` (9router and any other): **only** the table × token counts; a `cost` it sends is ignored.
- No usable token counts and no real cost: the answer is **withheld** (`upstream_error`), the owner is
  charged nothing and the reserved maximum is booked as `lost`.
- A price is never more than what was reserved; an excess is the platform's.

A repeated key never calls the upstream again. While the process that answered still holds it (10
minutes, memory only) it gets the same answer; otherwise `answer_unavailable` (charged once before) or
`outcome_unknown` / `upstream_error` (nothing charged). Message texts are never stored or logged.

## Environment

| Name | |
|---|---|
| `AIGATE_DSN` | own Postgres database (required; migrated at start) |
| `NATS_URL` plus the NKey variables of the `aigate` role's env file | |
| `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)` or `SERVICE_SIGNING_KEY + SERVICE_PUBLIC_KEYS (per-service Ed25519 identity, LAW-SECCLOSE-01; the old shared secret is removed)_FILE` | the platform master secret; aigate's service id is `aigate` |
| `AIGATE_UPSTREAMS_FILE` | JSON file, mode 0600 or stricter (required) |
| `REVENUE_ACCOUNT` | capture destination, default `system:revenue` |
| `AIGATE_HOLD_STEP_NANO` | default `100000000` (0.1 TON) |
| `AIGATE_HOLD_MAX_AGE` | default `1h`, at most `24h` |
| `HEALTH_ADDR` | default `:8094` (`/healthz`, `/readyz`) |
| `INSTANCE_ID`, `LOG_LEVEL` | |

Start state is closed: the service is off, there is no rate and the ceiling is 0, until the operator
saves settings. The TON/USD rate is set by the operator and stops being used after its TTL. (baseProg
prices are reachable only as formatted text through the panel's key resolver, so they are not used.)

The wallet must allow `aigate` to debit `user:*`. The built-in policy does; a deployment that sets
`DEBIT_POLICY` must add `aigate=user:*`, and one that sets a trusted-service list must add `aigate`.

## Adding an upstream

Add an entry to the upstreams file and restart:

```json
[
  {"name": "openrouter", "kind": "openrouter", "base_url": "https://openrouter.ai/api/v1", "api_key": "…"},
  {"name": "router", "kind": "compatible", "base_url": "https://router.example/v1", "api_key": "…"}
]
```

`base_url` ends before `/chat/completions`. Then save a model alias (`admin.model.save`) naming that
upstream, the model id and its **input and output price per million tokens** (required; a model
without a price is refused). An alias may name a second upstream and model, tried once when the first
refused before generating anything; both are billed at the alias's one price table.

Upstream behaviour: 60 s per attempt, 70 s per call, at most one retry and only after a connection that
was never made or a 429/502/503, and a per-process circuit breaker (5 failures, 30 s).

For customer traffic use only API keys whose terms allow use inside a product (see `SPEC.md`). With
9router, `usage` pass-through and tool calls are not documented: test them before enabling an alias.

## Upstream references

- OpenRouter chat completions: <https://openrouter.ai/docs/api-reference/chat-completion>
- Usage and `usage.cost`: <https://openrouter.ai/docs/use-cases/usage-accounting>
- Errors (also errors inside a 200): <https://openrouter.ai/docs/api-reference/errors>
- `provider.max_price`: <https://openrouter.ai/docs/guides/routing/provider-selection>
- No idempotency key is documented; a generation can be looked up afterwards with
  `GET /api/v1/generation?id=`: <https://openrouter.ai/docs/api-reference/overview>
- OpenCode Zen (not for customer traffic): <https://opencode.ai/docs/zen/>
- 9router: <https://github.com/decolua/9router>

## Tests

`devstack/check.sh aigate` from the repository root. They use a real Postgres and nats-server and a
fake wallet, creator and upstream; nothing calls a provider.
