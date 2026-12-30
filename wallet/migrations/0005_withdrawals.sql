-- 0005_withdrawals.sql — withdrawal requests, held at request time, settled by
-- an operator.
--
-- There is no private key on any server and no on-chain send anywhere in this
-- system. A user asks; the amount is HELD (the existing hold machinery, so it
-- leaves their spendable balance at once); an operator sends the TON by hand
-- from their own wallet and approves in the panel with the transaction hash;
-- only then does the ledger move the value out.
--
-- Postings (see WITHDRAW.md for the full table):
--
-- State machine: pending -> processing -> sent; pending -> cancelled (user only);
-- pending|processing -> rejected (operator). An operator must CLAIM a request
-- (pending -> processing) BEFORE sending the TON, and a claimed request can no
-- longer be cancelled by the user: otherwise the user could see the TON arrive,
-- cancel, get the hold back and keep both. approve is only legal from processing.
--
--   request   user:N:TON  -amount   hold:N:TON            +amount   (withdraw.hold)
--   claim     (no posting: the money stays held)
--   cancel    hold:N:TON  -amount   user:N:TON            +amount   (withdraw.release)
--   reject    hold:N:TON  -amount   user:N:TON            +amount   (withdraw.release)
--   approve   hold:N:TON  -amount   chain:ton   +(amount-fee)
--                                   system:revenue  +fee            (withdraw.sent)
--
-- chain:ton gaining value is the books recording "this much TON left the
-- platform". That is the ONLY way value may reach an external account, and the
-- last trigger in this file makes the database enforce it: a positive entry on
-- an external account is accepted only if it is the payout of a withdrawal
-- that is marked sent in the same transaction. Not walletd's API (which also
-- refuses an external destination), not a migration script, not a future
-- service can post there without a settled withdrawal behind it.

begin;

create type withdrawal_status as enum ('pending', 'processing', 'sent', 'rejected', 'cancelled');

create table withdrawals (
    id bigserial primary key,

    telegram_id bigint not null check (telegram_id > 0),

    -- TON only: the internal CREDIT asset can never leave. The assets table
    -- and the entries trigger of 0001 refuse it as well; this is the third lock.
    asset text not null references assets(asset) check (asset = 'TON'),

    -- amount_minor is what leaves the user (fee included); fee_minor is what the
    -- platform keeps; the operator sends amount - fee. Both are fixed at
    -- request time so a later configuration change cannot alter a pending
    -- request.
    amount_minor bigint not null check (amount_minor > 0),
    fee_minor    bigint not null check (fee_minor >= 0),

    address text not null check (address <> ''),
    memo    text not null default '' check (octet_length(memo) <= 120),

    status withdrawal_status not null default 'pending',

    -- claimed_by / claimed_at: the operator who started the payout. Set when the
    -- request becomes 'processing' and kept for the rest of its life.
    claimed_by    text,
    claimed_at    timestamptz,
    claim_key     text,

    -- tx_hash is the on-chain transaction the operator reports on approval.
    tx_hash       text,
    reject_reason text,
    decided_by    text,
    decided_at    timestamptz,

    -- The caller's idempotency keys (scoped by service id by the wallet):
    -- request_key makes a retried request return the same row instead of
    -- opening a second one; decide_key lets a retried decision answer
    -- "replayed" instead of "already decided".
    request_key text not null unique,
    decide_key  text,

    -- hold_id is the reservation that holds the user's money while pending.
    hold_id text not null unique,

    -- sent_tx is the ledger transaction that moved the payout to the outside
    -- world. The entries trigger below checks it.
    sent_tx uuid unique,

    created_at timestamptz not null,

    constraint the_fee_is_less_than_the_amount
        check (fee_minor < amount_minor),
    constraint only_an_open_request_is_undecided
        check ((status in ('pending', 'processing')) = (decided_at is null)),
    constraint only_an_open_request_has_no_decider
        check ((status in ('pending', 'processing')) = (decided_by is null)),
    constraint a_claim_has_an_operator_and_a_time
        check ((claimed_by is null) = (claimed_at is null) and (claimed_by is null or claimed_by <> '')),
    constraint a_processing_or_sent_request_was_claimed_and_a_pending_or_cancelled_one_was_not
        check ((status in ('processing', 'sent')) <= (claimed_by is not null)
           and (status in ('pending', 'cancelled')) <= (claimed_by is null)),
    constraint a_sent_request_has_a_hash_and_only_a_sent_one
        check ((status = 'sent') = (tx_hash is not null) and (tx_hash is null or tx_hash <> '')),
    constraint a_sent_request_has_a_settling_transaction_and_only_a_sent_one
        check ((status = 'sent') = (sent_tx is not null)),
    constraint a_rejected_request_has_a_reason_and_only_a_rejected_one
        check ((status = 'rejected') = (reject_reason is not null))
);

-- One transaction hash settles at most one withdrawal. Without this an
-- operator's typo (or a replayed hash) could "prove" two payouts with one.
create unique index withdrawals_tx_hash_key on withdrawals (tx_hash) where tx_hash is not null;
create index withdrawals_user_idx on withdrawals (telegram_id, id desc);
create index withdrawals_status_idx on withdrawals (status, id desc);

-- A decided withdrawal is final; a pending one cannot be rewritten. Approve
-- after cancel, a second approve, or editing the address after the fact all
-- die here even if the Go code is bypassed.
create or replace function assert_withdrawal_changes_are_legal()
returns trigger language plpgsql as $$
begin
    if old.status in ('sent', 'rejected', 'cancelled') then
        raise exception 'withdrawal % is already %, it cannot be changed', old.id, old.status
            using errcode = 'check_violation';
    end if;
    -- The legal moves. In particular pending -> sent (approving a request nobody
    -- claimed) and processing -> cancelled (the user cancelling after the
    -- operator started paying) are refused here whatever the Go code does.
    if not ((old.status = 'pending'    and new.status in ('processing', 'rejected', 'cancelled'))
         or (old.status = 'processing' and new.status in ('sent', 'rejected'))) then
        raise exception 'withdrawal %: % -> % is not a legal move', old.id, old.status, new.status
            using errcode = 'check_violation';
    end if;
    if old.claimed_by is not null and (new.claimed_by is distinct from old.claimed_by
       or new.claimed_at is distinct from old.claimed_at) then
        raise exception 'withdrawal %: who claimed it cannot be changed', old.id
            using errcode = 'check_violation';
    end if;
    if new.telegram_id <> old.telegram_id or new.asset <> old.asset
       or new.amount_minor <> old.amount_minor or new.fee_minor <> old.fee_minor
       or new.address <> old.address or new.memo <> old.memo
       or new.hold_id <> old.hold_id or new.request_key <> old.request_key
       or new.created_at <> old.created_at then
        raise exception 'withdrawal %: what was requested cannot be edited', old.id
            using errcode = 'check_violation';
    end if;
    return new;
end $$;

create trigger withdrawals_are_final
    before update on withdrawals
    for each row execute function assert_withdrawal_changes_are_legal();

create or replace function assert_withdrawals_cannot_be_deleted()
returns trigger language plpgsql as $$
begin
    raise exception 'withdrawal % cannot be deleted; its history is part of the audit trail', old.id
        using errcode = 'check_violation';
end $$;

create trigger withdrawals_are_never_deleted
    before delete on withdrawals
    for each row execute function assert_withdrawals_cannot_be_deleted();

-- ── the only way value reaches the outside world ──────────────────────────
--
-- 0001 already refuses an asset that may not leave. This adds: even for TON,
-- a positive entry on an external account must be the payout of a withdrawal
-- that has been marked sent. The withdrawal row is updated (status, sent_tx)
-- BEFORE the ledger transaction is posted, in the same database transaction,
-- so the check sees it; and it must match the amount exactly.
create or replace function assert_external_inflow_is_a_sent_withdrawal()
returns trigger language plpgsql as $$
declare
    kind account_type;
begin
    if new.minor <= 0 then
        return new;
    end if;
    select type into kind from accounts where id = new.account_id;
    if kind is distinct from 'external' then
        return new;
    end if;
    if not exists (
        select 1 from withdrawals w
         where w.sent_tx = new.transaction_id
           and w.status = 'sent'
           and w.asset = new.asset
           and w.amount_minor - w.fee_minor = new.minor
    ) then
        raise exception 'account % is external: value may reach it only as the payout of a sent withdrawal (transaction %)',
            new.account_id, new.transaction_id
            using errcode = 'check_violation';
    end if;
    return new;
end $$;

create trigger entries_external_inflow_is_a_withdrawal
    before insert on entries
    for each row execute function assert_external_inflow_is_a_sent_withdrawal();

-- withdrawal_holds_mismatch: every open (pending or processing) withdrawal has exactly one open hold
-- of its amount, and no withdrawal hold is open for a settled request. A row
-- here means a request and its reserved money have parted company.
create or replace function withdrawal_holds_mismatch()
returns table (withdrawal_id bigint, status withdrawal_status, amount_minor bigint, hold_state hold_state)
language sql stable as $$
    select w.id, w.status, w.amount_minor, h.state
      from withdrawals w
      left join holds h on h.id = w.hold_id
     where (w.status in ('pending', 'processing')
            and (h.id is null or h.state <> 'held' or h.amount_minor <> w.amount_minor))
        or (w.status = 'sent'      and (h.id is null or h.state <> 'captured' or h.captured_minor <> w.amount_minor))
        or (w.status in ('rejected', 'cancelled') and (h.id is null or h.state <> 'released'))
$$;

commit;
