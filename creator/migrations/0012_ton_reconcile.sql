-- 0012: automatic TON top-ups are paid from the outside world, and the ledger is
-- reconciled against the deposit address (wallet/TONWATCH.md section 13).
--
-- topups.source_account is the wallet party a top-up is credited FROM, decided
-- once when the approval is claimed and never changed afterwards:
--   'external:ton'     the account chain:ton (the money really arrived on chain)
--   'system:treasury'  card/manual top-ups (no chain behind them)
-- NULL on a row that was claimed before this migration: those were credited
-- from the treasury, and a retry must keep doing so.
--
-- ton_reconciliations is one row per reconciler run, newest last. It is the
-- operator's "on-chain X, credited Y, unmatched Z, difference D".
--
-- Additive: a creator that predates this ignores both.

begin;

alter table topups add column source_account text check (source_account is null or source_account <> '');

create table ton_reconciliations (
    id              bigserial primary key,
    at              timestamptz not null default now(),
    account         text   not null,
    onchain_nano    bigint not null default 0,
    credited_nano   bigint not null default 0,
    unmatched_nano  bigint not null default 0,
    difference_nano bigint not null default 0,
    shortfall_nano  bigint not null default 0 check (shortfall_nano >= 0),
    tolerance_nano  bigint not null default 0 check (tolerance_nano >= 0),
    chain_lt        bigint not null default 0,
    cursor_lt       bigint not null default 0,
    status          text   not null check (status in ('ok', 'surplus', 'lagging', 'shortfall', 'error')),
    detail          text   not null default ''
);
create index ton_reconciliations_by_time on ton_reconciliations (at desc);

commit;
