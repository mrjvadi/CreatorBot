# aigate — the platform's AI service (owner request 2026-12-22)

Owner: a service that connects to OpenRouter / OpenCode / 9router; a customer's bot that uses it pays
for tokens from the customer's wallet; with no balance only the AI part stops. First user: the shop
bot's assistant (`products/shop/SPEC.md` §3ب). RULE ZERO for every worker: graph first, refresh last.

## Decision: our own thin Go service, upstream by configuration
- All candidates speak the OpenAI-compatible chat API, so the upstream is a base URL + key + model map.
- **OpenRouter is the default:** many models behind one paid key, and each answer carries its real cost
  (`usage.cost`), so we bill from it and do not guess from token counts.
- **9router is a supported upstream (corrected 2026-12-22, owner was right that it is a general proxy).**
  MIT, runs on a VPS/Docker, one OpenAI-compatible endpoint and domain in front of many paid API keys
  (OpenRouter, OpenAI, Anthropic, custom), several accounts per provider, round robin, fallback.
  For customer traffic connect only paid API keys whose terms allow use inside a product. Personal
  subscription logins (Claude Pro/Max, ChatGPT/Codex) stay for the owner's own work, on a separate 9router
  instance: Anthropic forbids routing users' requests through them, OpenAI forbids making an account
  available to others. aigate still does the billing: 9router's cost is an estimate, per-customer budgets are
  not documented. So a 9router upstream is priced from our price table. Not documented, test before use:
  `usage` pass-through and tool calls. Hardening: REQUIRE_API_KEY=true (default false), INITIAL_PASSWORD
  (default 123456), own API_KEY_SECRET and JWT_SECRET, dashboard not public, prompt-changing features off.
- **OpenCode Zen: not for customer traffic** without written approval; its terms (effective 2026-11-25) say
  internal use only, not for the benefit of a third party. Any other compatible upstream without a cost field
  is priced from the same price table.
- Terms read 2026-12-22: code.claude.com/docs/en/legal-and-compliance, anthropic.com/legal/commercial-terms,
  openai.com/policies/services-agreement, openrouter.ai/terms, opencode.ai/legal/terms-of-service,
  raw.githubusercontent.com/decolua/9router/master/README.md. OpenAI and Anthropic also limit access by country.
- No third-party gateway (LiteLLM, Bifrost, new-api) now: budgets and charging must live in our own
  wallet anyway, and one more public-facing dependency holding the keys is not worth it. Bifrost
  (Apache-2.0) can be put behind the same base URL later.
Sources: openrouter.ai/blog/tutorials/llm-cost-per-customer, openrouter.ai/docs/api_reference/limits,
marktechpost.com/2026/10/14/best-ai-gateways-2026, github.com/decolua/9Router.

## Shape
Service `aigate` (daemon `aigated`), own Postgres database, NATS like the other services, skeleton as
in `mediaarchive`. Contract `platform-contracts/ai/v1`, role in `platform-nats/roles.go`.
- `svc.v1.ai.chat` — messages, optional tool definitions, max output tokens, model alias, idempotency
  key. Answer: text or tool calls, usage, price charged. Not streamed. The caller runs the tools; aigate
  never sees a product's database.
- `svc.v1.ai.status` — is AI on for me, balance state, price per model alias, this month's use.
- `svc.v1.ai.admin.*` (panel operator only) — models, prices, markup, limits, switches, usage by customer.

## Money
1. Payer = the owner of the calling instance, resolved by the platform and never taken from the request.
2. Price = upstream cost in USD × markup → TON at the current rate, integer nano-TON, rounded **up**.
   A rate older than its limit stops new calls (`rate_unavailable`), never guesses.
3. Before a call the largest possible price (input estimate + max output) must fit in a wallet **hold**.
   Small calls share one hold: opened in steps, captured for what was used when nearly spent or after an
   hour, the rest released. A hold that is about to expire is captured first.
4. No hold possible → `insufficient_balance`; nothing is sent upstream.
5. One idempotency key = one upstream call and one charge, also after a crash. A failed upstream call
   costs the customer nothing; an answer that was cut off but billed to us is charged.
6. Append-only usage ledger: instance, payer, model, tokens, upstream cost, rate, markup, price.
   Sum of captures = sum of the ledger, checked by a job.
   Unknown cost (no real cost and no usable `usage`): the answer is withheld, the customer pays nothing
   and the reserved maximum is booked as the platform's loss (confirmed 2026-12-22).
7. Limits: per customer per day (customer's own, optional), per instance requests a minute, and a daily
   ceiling for the **whole platform** in USD so that a bug or abuse cannot drain the upstream account.

## Safety
- Upstream keys only in an env file (0600); never in the database, logs, panel or errors.
- Message texts are not stored or logged; only counts. Errors to callers are classes, not upstream text.
- Request size, message count and tool count are capped; output tokens capped per alias.
- Upstream: timeout, at most one retry and only when nothing was generated, circuit breaker, optional
  second upstream per alias.
- Off by default for each instance; the bot's owner turns it on after seeing the price.

## Instance key (decided 2026-12-22)
The product NATS role is shared, so aigate issues one key per instance (hash stored). When the owner
switches AI on in the main panel, the hub asks `owner.set` for the key and hands it straight to the bot
over the hub's signed admin route (`PUT /api/ai-key`, owner only), where the bot stores it sealed. The key
never reaches the browser, a log or an error. If the bot does not take it, the hub switches AI back off
and says so. A bot whose product has no such route cannot be switched on.

## Steps
**A1** service, contract, NATS role, billing, fake upstream for tests. **A2** operator page and the
customer's switch, price and usage in the main panel. **A3** Telegram Business updates in
`platform-sdk-go/tg` and the assistant in the shop bot. Deploy needs the owner's key and OK.

## Tests required for A1
Concurrent calls cannot spend past the balance; same key twice (parallel, and after a crash between
answer and charge) = one charge; upstream error, timeout and cut-off; rounding up and overflow; stale rate;
hold expiry; platform ceiling; another tenant cannot pick a payer or read usage; unknown model or missing
price refused; key and message text appear in no log or error; captures equal ledger.
