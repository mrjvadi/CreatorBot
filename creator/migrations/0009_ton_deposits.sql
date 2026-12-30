-- 0009: automatic TON deposit watching (wallet/TONWATCH.md).
--
-- ton_cursor is how far creatord has read the deposit address; ton_deposits is
-- one row per incoming transaction it looked at, keyed by the transaction
-- hash. The hash is the idempotency key: a replay after a restart finds its
-- row and does nothing. Rows that were not credited stay as the operator's
-- list of unmatched deposits:
--
--   select * from ton_deposits where outcome <> 'credited' order by lt;
--
-- Additive: a creator that predates this ignores both tables.

begin;

create table ton_cursor (
    account    text primary key check (account <> ''),   -- raw "wc:hex" form
    lt         bigint not null check (lt >= 0),
    tx_hash    text   not null default '',
    updated_at timestamptz not null default now()
);

create table ton_deposits (
    tx_hash     text primary key check (tx_hash ~ '^[0-9a-f]{64}$'),
    lt          bigint not null check (lt > 0),
    utime       bigint not null,
    source      text   not null default '',
    amount_nano bigint not null check (amount_nano >= 0),
    comment     text   not null default '',
    topup_id    bigint references topups (id),
    -- pending_credit is the only non-final value: a credit that was started.
    outcome     text   not null check (outcome in (
                    'pending_credit', 'credited', 'underpaid', 'no_memo', 'unknown_memo',
                    'already_decided', 'bounced', 'aborted', 'wrong_asset',
                    'predates_request', 'not_final')),
    detail      text   not null default '',
    created_at  timestamptz not null default now(),
    resolved_at timestamptz
);
create index ton_deposits_by_topup on ton_deposits (topup_id) where topup_id is not null;
create index ton_deposits_unmatched on ton_deposits (lt) where outcome <> 'credited';

-- A top-up is paid at most once by the chain: two transactions cannot both be
-- credited to the same request.
create unique index ton_deposits_one_credit_per_topup on ton_deposits (topup_id)
    where outcome in ('credited', 'pending_credit');

commit;
