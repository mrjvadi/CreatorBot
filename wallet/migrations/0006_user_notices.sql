-- 0006_user_notices.sql — a transactional outbox for telling a user that their
-- withdrawal was sent or rejected.
--
-- walletd never holds a Telegram token (STRUCTURE.md keeps the ledger process
-- and Telegram apart). So it does not send; it writes a row here IN THE SAME
-- TRANSACTION as the decision. A decision therefore cannot lose its notice
-- (both commit or neither does), and a decision that rolled back leaves none.
-- walletbot claims rows over NATS (notices.claim), sends them, and acknowledges
-- (notices.ack).
--
-- Delivery is AT LEAST ONCE: a crash between the Telegram send and the ack
-- makes the lease expire and the row is claimed again, so a user may rarely get
-- the same message twice. Never a lost one. That trade is deliberate (WITHDRAW.md).
--
-- No notice is written for a user's own cancel (they just did it), and a
-- replayed decision writes nothing: dedupe_key is unique per (kind, withdrawal).

begin;

create table user_notices (
    id bigserial primary key,

    telegram_id bigint not null check (telegram_id > 0),

    kind text not null check (kind in ('withdraw_sent', 'withdraw_rejected')),

    -- withdrawal id, amount/fee/payout in minor units, tx_hash or reason.
    payload jsonb not null,

    -- 'withdraw_sent:12': one notice per decision, however often it is retried.
    dedupe_key text not null unique,

    created_at timestamptz not null default now(),

    -- A claimer holds a row until leased_until; after that anyone may take it.
    leased_until timestamptz,

    -- Set when the row is finished: delivered, or given up on (dead).
    delivered_at timestamptz,
    outcome text check (outcome in ('delivered', 'dead')),

    -- How many times a claimer has taken the row.
    attempts int not null default 0 check (attempts >= 0),

    check ((delivered_at is null) = (outcome is null))
);

-- The claim query only ever looks at unfinished rows.
create index user_notices_open on user_notices (id) where delivered_at is null;

commit;
