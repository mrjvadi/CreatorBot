# Channel/group publishers + platform-wide verification (owner request 2026-12-18)

Owner's intent: people who own a Telegram **channel or group but no bot** can earn from
ADS join campaigns. One **verification system for the whole platform** scores every
traffic source (bot join-wall, channel, group, banner view) and every user; bad quality
lowers pay gradually until the source is "suspicious" and gets nothing. The operator
sees every detail and can ban a user or a chat. Users and publishers never notice the
checks.

RULE ZERO for every agent: query the graph first
(`cd ../rewrite-graph && export PATH=$HOME/.local/bin:$PATH && graphify query|explain|path`),
refresh it after changes (`cp graphify-out/graph.json graphify-out/graph.prev.json &&
$(cat graphify-out/.graphify_python) ./regraph.py`). Code standard: `rules/25-code-quality.md`,
gate `devstack/check.sh <modules>`. Migrations are expand-only. No deploy, no git.

## 0. Decisions (owner + defaults the operator can change)

| Item | Value |
|---|---|
| Campaign kinds that go to publishers | **join only** (pay per join) |
| Who decides post lifetime / whether a campaign goes to publishers | the advertiser, on the campaign (`publishers bool`, `post_hours int`, default 24, 1..168) |
| Channel minimum | 1000 members; **manual operator review**; operator sets a **fixed rate per channel** (minor TON per 1000 joins), editable any time |
| Group minimum | 200 members; **7-day silent measurement**, then auto-active if group score ≥ `group_min_score` (default 50); operator can disable/override |
| Group rate | operator table of **score tiers → rate** (minor TON per 1000 joins) |
| Daily cap | 3 ad posts per chat per day (operator default; owner of chat may lower) |
| Approval before posting | owner chooses per chat: `manual` (bot DMs a preview with «بگذار / نه» in PV; no answer in 2h = skip) or `auto` |
| Time windows | per chat: 24h or Tehran ranges (reuse `products/kit/schedule`) |
| Payout | existing stay tiers (1 min … 7 days) × chat rate × **quality multiplier**; paid to `user:<telegram id of chat owner>` |

## 1. Platform-wide verification (`ads/internal/trust`, extended — not a new service)

One package scores **sources** and **users**. Every score = number 0..100 + label
(trusted/normal/suspicious/high_risk, existing) + reason keys + the window it covers.

### 1.1 Source key
`source` string, used as the membership `instance` key everywhere:
`inst-…` (bot, unchanged), `chan:<chat_id>`, `grp:<chat_id>`. Banner views keep their
own table but score under the bot's key with view signals (existing).

### 1.2 Common signals (all sources)
Stored per membership row (expand migration on `memberships`): `posted_at` (when the link/
button the user acted on was shown — post time for chats, join-wall shown time for bots
when known), `clicked_at` (join time from Telegram), `link` (invite link name), `via`
(`bot|chan|grp`).
- **instant**: share of joins with `clicked_at - posted_at < 5s` (reason `instant_clicks`).
- **fixed_delay**: per user over their last N≥4 joins anywhere, coefficient of variation
  of reaction delay < 0.15 (humans vary) → user flag; source reason `fixed_delay` = share
  of joins from such users.
- **same_hour**: per user, ≥80% of joins in the same hour-of-day (N≥5) → user flag;
  source reason `same_hour`.
- existing: `short_stays`, `low_retention`, `mass_join`, `farm_users`.
- **account**: from what Telegram gives at join (`is_bot`, no username, `is_premium`, id
  range as rough age) → `thin_accounts` share.

### 1.3 Source-specific extras
- **Channel**: member-count trend (sampled hourly by member-bot: `getChatMemberCount`):
  jumps then drops after each post (`count_spikes`); ad post views / members if available
  (`low_reach`). No messages.
- **Group**: the group-watcher report (§3) is one factor: activity score.
- **Bot**: existing signals + reaction delay to the join-wall button.
- **Banner view**: existing caps + same_hour/repeat patterns per user.

### 1.4 User score
Per Telegram user, platform-wide: farmer (existing), fixed_delay, same_hour, instant share,
thin account, banned. A **suspicious user's join pays nobody** (row kept, `void_reason`).

### 1.5 Quality multiplier (gradual)
`q` in [0,1] per source, from the source score with smoothing: daily
`q_new = q_old + 0.3·(target(score) − q_old)`, `target` = 1 at score ≥ 70, linear to 0 at
score 20. Starts at 1 for channels (reviewed), 0.8 for groups after measurement, 1 for bots.
Pay = base × `q`. Source label `suspicious` or worse → **no payout** (held for the
operator, existing AD-07 path) and **no new posts/slots**. History of `q` and score kept
daily (`source_scores` table) for the panel chart.

## 2. Contracts (`platform-contracts`)

New package `publisher/v1`:
- `Chat{ID, Kind: channel|group, Title, Username, Owner int64 (telegram id), Members int,
  State: measuring|review|active|disabled|banned|suspicious, Rate Money (channel),
  Tier string (group), Score, Q, Approval: manual|auto, Windows, DailyCap, Bot string}`.
- Events (member-bot / group-watcher → ads):
  - `evt.v1.publisher.chat.seen` — bot added/removed/rights changed in a chat (who added it).
  - `evt.v1.publisher.chat.members` — member count sample.
  - `evt.v1.publisher.post.done` — {campaign, chat, message_id, posted_at} / removed.
  - `evt.v1.publisher.join` — {campaign, chat, user, invite_link name, at, is_bot, has_username, is_premium}
    emitted by the member-bot that is admin in the **advertiser** channel from
    `chat_member` updates whose `invite_link.name` starts `pub:`; leave events too.
  - `evt.v1.publisher.group.activity` — daily group activity report (§3).
- Requests (ads → bots): `svc.v1.publisher.<bot>.post` {campaign creative, chat, link, expires}
  → message_id; `svc.v1.publisher.<bot>.unpost`; `svc.v1.publisher.<bot>.ask` (PV approval;
  reply arrives as `evt.v1.publisher.ask.answer`); `svc.v1.member.link.create`
  {advertiser chat, name `pub:<campaign>:<chat>`, expire} → invite link; `.revoke`.
- Panel/ops (hub → ads, existing `svc.v1.ads.>` pattern): publisher chats list/detail,
  review decide (+rate), tier table, settings, ban/unban chat, ban/unban user, audit
  queries (§5), owner's own chats + settings + earnings.
- NATS roles in `platform-nats/roles.go`: member-bot and group-watcher publish their
  events and answer their `svc.v1.publisher.<bot>.*`; ads subscribes/requests. Add tests.

## 3. Group watcher (new module `groupwatch/`, own DB, own bot token)

A Go service + Telegram bot (`platform-sdk-go/tg`, `products/kit/run`, pgstore). Added by
the group owner as **admin** (sees all messages; rights: post, delete). It:
- registers the group (§2 chat.seen), samples member count, posts/unposts ads, asks
  approval in PV (owner must /start it; the bot tells them how in Persian).
- **silently measures**, storing **no message text** — only per-message features computed
  in memory: sender, time, reply-to-user, is_forward, has_link, sticker/media-only, word
  count, useful-word count (Persian+English tokenizer, stop-word list, len ≥ 2, not a pure
  number/emoji), and a 64-bit hash of the normalised text kept 48h for duplicate detection.
- daily per-group report → score 0..100 with reasons: `active_ratio` (distinct senders 7d /
  members), `content` (useful words/message, lexical diversity via distinct hashed tokens,
  duplicate share, link/forward/sticker-only share), `conversation` (reply share, distinct
  reply pairs), `spread` (Gini of messages per sender; flat 24/7 hour profile), `members`
  (bots, deleted, new ids, join waves, never-speaking joiners), `cross_group` (users seen
  in many of our groups). Weights in one table, tested.
- never writes in the group except ad posts; never reacts to users.

## 4. ADS (`ads/`)

- Store (migration 0008, expand-only): `publisher_chats`, `publisher_settings`,
  `publisher_posts` (campaign, chat, message_id, link, posted_at, expires_at, removed_at,
  state), `publisher_links`, `group_tiers`, `source_scores` (daily), `bans`
  (user|chat, by, reason, at), `audit_events` (append-only: every post, link, join, leave,
  tier reached, payout line, hold, void, ban, review, rate change; with actor). Memberships
  get `posted_at, clicked_at, link, via, void_reason` (§1.2).
- Scheduler: every few minutes, for active publisher chats inside their windows and under
  the daily cap, pick a running join campaign with `publishers=true`, budget left, ready
  (member-bot admin in advertiser channel), not already posted there, not banned; create
  link → ask (manual) or post (auto) → record; unpost + revoke at `expires_at` or when the
  campaign ends/exhausts.
- Join attribution from `evt.v1.publisher.join` → membership with source `chan:`/`grp:`;
  stay checks via the existing member-check path; settlement adds publisher dues using
  chat rate × stay share × `q`, keyed transfers like today (`settle:<source>:<day>`).
- Bans: banned user → their unpaid rows voided; banned chat → no posts, unpaid held/voided
  by operator choice. All in `audit_events`.

## 5. Panel (`panel/`, hub + web)

Operator (admin):
- **Publishers**: queue of channels awaiting review (members, owner, sample) → approve with
  rate / reject; list of all chats with state, score, `q` trend, rate/tier, earnings; edit
  rate; disable/enable; ban.
- **Group tiers** and defaults (daily cap, group_min_score) on the pricing page.
- **Verification**: per source and per user: score, label, reasons (translated), `q` chart,
  recent joins with delays; ban/unban user.
- **Audit drill-down**: by campaign / by chat / by user — every post, link, join, leave,
  stay tier, payout line (wallet key), hold, void, ban; filter + CSV export.
Publisher (owner of chats):
- «کانال‌ها و گروه‌های من»: how to add the bot (button links), state, settings (approval
  mode, windows, daily cap ≤ operator max), earnings per chat. No scores shown.
Advertiser: campaign form gets «نمایش در کانال‌ها و گروه‌ها» + post lifetime.

Persian UI, compact, same panel design; screenshots light/dark × desktop/mobile for review.
