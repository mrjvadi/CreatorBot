-- 0004_p2p_daily_usage.sql — the per-sender daily cap on user-to-user transfers.
--
-- The Telegram bot is the one caller that can ask the wallet to move one
-- user's TON to another (svc.v1.wallet.p2p). The bot is the most exposed
-- service on the platform, so the wallet itself bounds what a compromised bot
-- could do: no more than a fixed amount per sender per UTC day, whatever the
-- bot asks for.
--
-- The cap is enforced in the SAME database transaction as the ledger posting,
-- by one conditional upsert (see store.P2PTransfer):
--
--     insert ... on conflict (telegram_id, day) do update
--         set used_minor = used_minor + $amount
--         where used_minor + $amount <= $cap
--
-- Two concurrent transfers by the same sender serialise on that row, so they
-- cannot both pass the cap; a transfer that is refused rolls back the posting
-- with it; an idempotent replay never reaches the upsert, so it consumes
-- nothing. The cap value itself is configuration (P2P_DAILY_CAP_MINOR), not
-- schema, so it can change without a migration.

begin;

create table p2p_daily_usage (
    telegram_id bigint      not null check (telegram_id > 0),

    -- day is the UTC calendar day of the injected clock, never the database's.
    day         date        not null,

    -- used_minor is TON in nanoton. Never negative: the cap is consumed, never
    -- refunded (a refused transfer rolls back with its consumption).
    used_minor  bigint      not null check (used_minor >= 0),

    updated_at  timestamptz not null default now(),

    primary key (telegram_id, day)
);

create index p2p_daily_usage_day_idx on p2p_daily_usage (day);

commit;
