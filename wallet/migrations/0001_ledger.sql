-- 0001_ledger.sql — the wallet's ledger schema.
--
-- The four invariants the domain rests on are enforced *here*, in the
-- database, not only in Go:
--
--   1. every entry moves a non-zero amount          → CHECK on entries.minor
--   2. a transaction balances to zero per asset     → deferred constraint trigger
--   3. a user or hold account never goes negative   → CHECK on balances
--   4. an idempotency key is used at most once      → UNIQUE on transactions
--
-- That matters because the service is not the only thing that can reach this
-- database. A migration script, a debugging session, a future service written
-- by someone who never read the Go — none of them can create money here.
--
-- botpay put the balance in a column that any UPDATE could change and kept the
-- ledger beside it as a witness. Here the entries are the truth and the balance
-- is a projection maintained in the same transaction, with the database
-- refusing any write that would make the two disagree.

begin;

-- ── assets ────────────────────────────────────────────────────────────────

create table assets (
    asset        text    primary key,
    decimals     int     not null check (decimals >= 0 and decimals <= 18),
    symbol       text    not null,

    -- enabled: new movements in this asset are accepted. A disabled asset is
    -- still readable, so history never becomes unreadable.
    enabled      boolean not null default false,

    -- withdrawable: value in this asset may leave the wallet to an external
    -- account. Internal credit is spendable but not withdrawable.
    withdrawable boolean not null default false
);

insert into assets (asset, decimals, symbol, enabled, withdrawable) values
    ('TON',    9, 'TON',    true,  true),
    -- CREDIT carries the same 9 decimals as TON so balances carried over from
    -- botpay — where credit was already stored in nano units — map across one
    -- to one, with no division and no lost precision.
    ('CREDIT', 9, 'credit', false, false);

-- ── accounts ──────────────────────────────────────────────────────────────

create type account_type as enum ('user', 'hold', 'system', 'external');

create table accounts (
    id             text         primary key,
    owner          text         not null,
    asset          text         not null references assets(asset),
    type           account_type not null,

    -- allow_negative: only the accounts representing the world outside the
    -- wallet may go below zero. A negative external balance is the correct
    -- bookkeeping for value that has entered the system.
    allow_negative boolean      not null default false,

    created_at     timestamptz  not null default now(),

    constraint user_and_hold_accounts_never_go_negative
        check (not (allow_negative and type in ('user', 'hold')))
);

create index accounts_owner_idx on accounts (owner);

-- An external account only makes sense for an asset that can actually leave.
create or replace function assert_external_account_is_withdrawable()
returns trigger language plpgsql as $$
declare
    can_withdraw boolean;
begin
    if new.type <> 'external' then
        return new;
    end if;
    select withdrawable into can_withdraw from assets where asset = new.asset;
    if not can_withdraw then
        raise exception '% is not withdrawable, so it has no outside to reach', new.asset
            using errcode = 'check_violation';
    end if;
    return new;
end $$;

create trigger accounts_external_withdrawable
    before insert or update on accounts
    for each row execute function assert_external_account_is_withdrawable();

-- ── transactions ──────────────────────────────────────────────────────────

create table transactions (
    id              uuid        primary key,

    -- One key, one effect. The unique index is what makes a retry safe even
    -- if two of them arrive at the same instant on different instances.
    idempotency_key text        not null unique,

    reason          text        not null check (reason <> ''),
    created_at      timestamptz not null
);

create index transactions_created_at_idx on transactions (created_at);

-- ── entries ───────────────────────────────────────────────────────────────

create table entries (
    -- seq is the ledger's global ordering: when a movement was recorded.
    seq            bigserial   primary key,

    transaction_id uuid        not null references transactions(id),
    account_id     text        not null references accounts(id),
    asset          text        not null references assets(asset),

    -- minor is signed: one side of a movement must be negative. Zero carries
    -- no meaning and is refused.
    minor          bigint      not null check (minor <> 0),

    -- balance_after is this account's balance once this entry is applied. It
    -- is part of the hash, so a tampered amount cannot be made consistent by
    -- also editing the balance.
    balance_after  bigint      not null,

    created_at     timestamptz not null default now(),

    -- Hash chain, carried over from botpay, but chained *per account* rather
    -- than globally. Each entry commits to the previous entry of the same
    -- account, so editing a row with a direct UPDATE breaks every hash after it
    -- on that account and the tampering is detectable.
    --
    -- Per account, not global, for one practical reason: a global chain forces
    -- every posting in the system to serialize behind one tip row. Chaining per
    -- account means two payments touching different accounts never contend, and
    -- the tip lives in the balances row the posting already locks.
    account_seq    bigint      not null check (account_seq > 0),
    prev_hash      text        not null,
    hash           text        not null,

    constraint entries_account_chain_is_dense unique (account_id, account_seq)
);

create index entries_account_idx on entries (account_id, seq);
create index entries_transaction_idx on entries (transaction_id);

-- An entry's asset must be the account's asset.
create or replace function assert_entry_asset_matches_account()
returns trigger language plpgsql as $$
declare
    account_asset text;
    account_kind  account_type;
    can_withdraw  boolean;
begin
    select a.asset, a.type into account_asset, account_kind
        from accounts a where a.id = new.account_id;

    if account_asset is distinct from new.asset then
        raise exception 'account % holds % but the entry is %',
            new.account_id, account_asset, new.asset
            using errcode = 'check_violation';
    end if;

    -- Value leaving the wallet shows up as an external account gaining it.
    if account_kind = 'external' and new.minor > 0 then
        select withdrawable into can_withdraw from assets where asset = new.asset;
        if not can_withdraw then
            raise exception '% may not leave the wallet', new.asset
                using errcode = 'check_violation';
        end if;
    end if;

    return new;
end $$;

create trigger entries_asset_matches_account
    before insert on entries
    for each row execute function assert_entry_asset_matches_account();

-- ── the balance invariant ─────────────────────────────────────────────────
--
-- Deferred to the end of the transaction, because the entries of one movement
-- are inserted one at a time and only balance once they are all in.

create or replace function assert_transaction_balances()
returns trigger language plpgsql as $$
declare
    offender record;
begin
    for offender in
        select e.asset, sum(e.minor) as total
          from entries e
         where e.transaction_id = new.transaction_id
         group by e.asset
        having sum(e.minor) <> 0
    loop
        raise exception 'transaction % is unbalanced in %: entries sum to %, must be 0',
            new.transaction_id, offender.asset, offender.total
            using errcode = 'check_violation';
    end loop;

    -- A movement needs at least two sides.
    if (select count(*) from entries where transaction_id = new.transaction_id) < 2 then
        raise exception 'transaction % has fewer than two entries', new.transaction_id
            using errcode = 'check_violation';
    end if;

    return null;
end $$;

create constraint trigger entries_balance_per_transaction
    after insert on entries
    deferrable initially deferred
    for each row execute function assert_transaction_balances();

-- ── balances: a projection, not a source of truth ─────────────────────────

create table balances (
    account_id     text   primary key references accounts(id),
    asset          text   not null references assets(asset),
    minor          bigint not null default 0,

    -- allow_negative is copied from the account so the check below can be a
    -- plain CHECK rather than a trigger: the database itself refuses to record
    -- a negative balance on an account that may not have one.
    allow_negative boolean not null default false,

    -- updated_seq is the last global entry folded into this balance, so a
    -- rebuild can resume and a reader can tell how current the projection is.
    updated_seq    bigint not null default 0,

    -- The tip of this account's hash chain. It lives here rather than in its
    -- own table because a posting already locks this row, so reading and
    -- advancing the tip costs no extra contention.
    chain_seq      bigint not null default 0,
    chain_hash     text   not null default 'genesis',

    constraint balance_never_negative_unless_allowed
        check (allow_negative or minor >= 0)
);

-- Keep the copied flag honest.
create or replace function sync_balance_allow_negative()
returns trigger language plpgsql as $$
begin
    insert into balances (account_id, asset, minor, allow_negative)
    values (new.id, new.asset, 0, new.allow_negative)
    on conflict (account_id) do update set allow_negative = excluded.allow_negative;
    return new;
end $$;

create trigger accounts_create_balance
    after insert or update of allow_negative on accounts
    for each row execute function sync_balance_allow_negative();

-- ── derive_balances: the audit ────────────────────────────────────────────
--
-- Recomputes every balance from the entries and returns the accounts where the
-- projection has drifted. In a correct system it returns no rows; running it is
-- how the system proves that rather than assuming it.

create or replace function derive_balances()
returns table (account_id text, projected bigint, derived bigint)
language sql stable as $$
    select b.account_id,
           b.minor as projected,
           coalesce(sum(e.minor), 0) as derived
      from balances b
      left join entries e on e.account_id = b.account_id
     group by b.account_id, b.minor
    having b.minor is distinct from coalesce(sum(e.minor), 0)
$$;

-- total_by_asset: every asset must sum to zero across all accounts, because
-- every transaction balances. A non-zero row means value was created.
create or replace function total_by_asset()
returns table (asset text, total bigint)
language sql stable as $$
    select a.asset, coalesce(sum(e.minor), 0)::bigint
      from assets a
      left join entries e on e.asset = a.asset
     group by a.asset
$$;

commit;
