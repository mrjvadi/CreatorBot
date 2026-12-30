-- 0002_holds.sql — durable two-phase reservations.
--
-- A hold is what lets "the buyer clicked pay" and "the thing was delivered" be
-- separate moments without ever letting the same funds be spent twice. Creator
-- places one, provisions, and then captures or releases.
--
-- The reservation has to outlive the process that made it. A hold that existed
-- only in memory would be lost by a redeploy, leaving the funds sitting in a
-- hold account with nothing recording why they are there or who may settle
-- them — money neither the buyer nor the platform can reach.
--
-- The movements themselves are ordinary ledger transactions; this table only
-- records what a reservation means and how far along it is. Its constraints
-- stop a hold from reaching a state its numbers do not support.

begin;

create type hold_state as enum ('held', 'captured', 'released');

create table holds (
    -- id is chosen by the caller and derived from whatever the hold is for,
    -- so that a retry addresses the same reservation instead of opening a
    -- second one against the same balance.
    id text primary key,

    -- owner_account is where the funds came from and where a release returns
    -- them. hold_account is where they sit meanwhile: still the owner's, no
    -- longer spendable.
    owner_account text not null references accounts(id),
    hold_account  text not null references accounts(id),

    asset        text   not null references assets(asset),
    amount_minor bigint not null check (amount_minor > 0),

    state hold_state not null default 'held',

    -- captured_minor is how much was actually taken. A capture may be for less
    -- than the hold; the remainder goes back to the owner in the same posting.
    captured_minor bigint not null default 0 check (captured_minor >= 0),

    -- The postings this hold produced, so an auditor can walk from a
    -- reservation to the entries that moved its money.
    place_tx  uuid not null references transactions(id),
    settle_tx uuid references transactions(id),

    created_at timestamptz not null,
    settled_at timestamptz,

    -- A state and the facts it implies have to arrive together.
    constraint a_settled_hold_has_a_settling_transaction
        check ((state = 'held') = (settle_tx is null)),
    constraint a_settled_hold_has_a_settling_time
        check ((state = 'held') = (settled_at is null)),
    constraint only_a_captured_hold_has_a_captured_amount
        check (state = 'captured' or captured_minor = 0),
    constraint a_capture_cannot_exceed_its_hold
        check (captured_minor <= amount_minor),
    constraint a_capture_takes_something
        check (state <> 'captured' or captured_minor > 0),
    constraint a_hold_moves_between_two_accounts
        check (owner_account <> hold_account)
);

create index holds_owner_idx on holds (owner_account) where state = 'held';
create index holds_open_idx on holds (created_at) where state = 'held';

-- The hold account must actually be one. Putting a reservation into an
-- ordinary account would make the funds look spendable again.
create or replace function assert_hold_account_is_a_hold_account()
returns trigger language plpgsql as $$
declare
    kind account_type;
    owner_kind account_type;
begin
    select type into kind from accounts where id = new.hold_account;
    if kind is distinct from 'hold' then
        raise exception 'account % is a % account, not a hold account', new.hold_account, kind
            using errcode = 'check_violation';
    end if;

    select type into owner_kind from accounts where id = new.owner_account;
    if owner_kind = 'hold' then
        raise exception 'account % is a hold account and cannot own a hold', new.owner_account
            using errcode = 'check_violation';
    end if;
    return new;
end $$;

create trigger holds_account_kinds
    before insert on holds
    for each row execute function assert_hold_account_is_a_hold_account();

-- A settled hold is final. Re-capturing or re-releasing one would post a
-- second movement against funds that are no longer there.
create or replace function assert_a_settled_hold_stays_settled()
returns trigger language plpgsql as $$
begin
    if old.state <> 'held' and new.state <> old.state then
        raise exception 'hold % is already %, it cannot become %', old.id, old.state, new.state
            using errcode = 'check_violation';
    end if;
    if new.amount_minor <> old.amount_minor or new.asset <> old.asset
       or new.owner_account <> old.owner_account or new.hold_account <> old.hold_account then
        raise exception 'hold %: what was reserved cannot be edited after the fact', old.id
            using errcode = 'check_violation';
    end if;
    return new;
end $$;

create trigger holds_settlement_is_final
    before update on holds
    for each row execute function assert_a_settled_hold_stays_settled();

-- open_holds: reservations still waiting to settle.
--
-- A hold that has been open a long time is money the buyer cannot spend and
-- the platform has not earned — worse than either outcome, which is why
-- finding them is not optional.
create or replace function open_holds(older_than interval)
returns table (id text, owner_account text, asset text, amount_minor bigint, open_for interval)
language sql stable as $$
    select h.id, h.owner_account, h.asset, h.amount_minor, now() - h.created_at
      from holds h
     where h.state = 'held'
       and now() - h.created_at > older_than
     order by h.created_at
$$;

-- held_total_by_asset: how much is reserved right now, per asset. It must
-- always equal the sum of the hold accounts' balances; a difference means a
-- hold and its money have parted company.
create or replace function held_total_by_asset()
returns table (asset text, from_holds bigint, from_accounts bigint)
language sql stable as $$
    select a.asset,
           coalesce((select sum(h.amount_minor) from holds h
                      where h.state = 'held' and h.asset = a.asset), 0)::bigint,
           coalesce((select sum(b.minor) from balances b
                       join accounts acc on acc.id = b.account_id
                      where acc.type = 'hold' and b.asset = a.asset), 0)::bigint
      from assets a
$$;

commit;
