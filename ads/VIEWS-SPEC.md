# View campaigns + per-100 TON pricing (owner request 2026-12-18)

Owner (verbatim): «یه نوع تبلیغ داریم که به کاربر یه تبلیغ یا یه بنر رو نمایش میده و اینو بر اساس تعداد بازدید نمایش میده. یعنی یه کاربر فقط یه بار میتونه نمایشش ببینتش، نه اینکه یه کاربر 10 بار نمایش بده و 10 بار واریز به حسابش بکنه … داخل همون کمپین، میتونه نوع عضویت ممبری داشته باشه، نوع بنر تبلیغاتی داشته باشه. همه اینا با هزینه انجام میشه و هزینه رو بر اساس هر 100 تا حساب بکن … فقط تن باشه.»

Binding: rules/25-code-quality.md. Platform ads = `ads/` (adsd, adsbot), contract `platform-contracts/sponsor/v1` + `ads/v1`, product side `products/uploader`, panel advertiser + operator pages.

## Campaign kinds
- `join` (existing CPJ with stay tiers) and NEW `view`.
- Price for both: TON minor per 100 units (`price_per_100`). Earned for n units = floor(n × price_per_100 / 100) (never round up; remainder is not invented). Existing join campaigns migrate their per-member price to per-100 (×100); asset TON only (refuse anything else).
- Budget is the ceiling for both; exhausted → stops.

## View creative
- Text (≤1024, HTML-safe subset), up to 3 URL buttons (t.me or https), optional photo. Advertiser sends it to adsbot (a post or photo+caption); adsbot downloads the photo (≤1 MB, jpeg/png, re-encoded/validated), adsd stores bytes; paneld serves it publicly at `https://<PUBLIC_URL>/m/ads/<sha256>.jpg` (immutable, unguessable, cache headers). Products send it with sendPhoto(URL) so no bot needs to be a member anywhere.
- Operator approval as for join campaigns (content review).

## Showing (products: uploader)
- Sponsor slots answer gains view slots (signed like the rest): `{kind:"view", campaign_id, text, entities?, photo_url?, buttons}`.
- Uploader shows at most ONE view ad per delivery, before the files, only in private chats, with a per-user cooldown (default 10 min, setting), never the same campaign twice to the same user (local Redis seen-set per campaign until it ends) — and never blocks or delays delivery (send failure = skip).
- After the ad message is actually sent, the product publishes `evt.v1.sponsor.view {instance, campaign_id, user_id, message_id, at}`.

## Counting and paying
- adsd records a view only if (campaign, user) is new GLOBALLY (unique constraint) — the first bot that showed it gets it; later reports are ignored (idempotent). Per-instance sanity caps (views/user/day, views/instance/minute) flag fraud → trust layer.
- Daily settlement like joins: the renter of the showing instance gets category rate × free-bot share minus fee, per 100 views, from the campaign budget; all TON.
- Owner of the bot sees views and earnings in the panel; advertiser sees unique views, spend, remaining.

## Bots and panel
- adsbot wizard: first step «نوع کمپین: عضویت / بازدید بنر»; price asked «هر ۱۰۰ عضو/بازدید چند TON»; view creative step (send the post).
- Panel advertiser page and operator campaigns: kind chip, per-100 price, unique views / joins, spend; operator pricing page per-100 defaults.
