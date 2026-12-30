-- 0007: operator refunds.
--
-- A refund is a new balanced transaction (reason 'admin.refund') that moves
-- money the platform received back to the user who paid it. The original is
-- never edited. This table ties the two together, with who and why, and is
-- what "how much is left to refund" is computed from. Rows are never changed
-- or deleted, and the database itself refuses a refund above what the payer
-- paid to the platform in the original. The payer is told through the wallet
-- bot's notices. Additive; the notice kinds are widened.

begin;

create table refunds (
    idempotency_key text        primary key,
    original_id     uuid        not null references transactions(id),
    transaction_id  uuid        not null unique references transactions(id),
    minor           bigint      not null check (minor > 0),
    actor           text        not null check (actor <> ''),
    reason          text        not null check (reason <> ''),
    created_at      timestamptz not null default now(),

    constraint a_refund_is_not_its_own_original check (original_id <> transaction_id)
);

create index refunds_original_idx on refunds (original_id);

create or replace function assert_refund_fits()
returns trigger language plpgsql as $$
declare
    received bigint;
    paid     bigint;
    refunded bigint;
begin
    if exists (select 1 from refunds where transaction_id = new.original_id) then
        raise exception 'a refund cannot be refunded' using errcode = 'check_violation';
    end if;
    select coalesce(sum(minor), 0) into received from entries
     where transaction_id = new.original_id and asset = 'TON' and minor > 0 and account_id like 'system:revenue%';
    -- What the payer put in: a system account may have covered the rest.
    select coalesce(-sum(e.minor), 0) into paid from entries e join accounts a on a.id = e.account_id
     where e.transaction_id = new.original_id and e.asset = 'TON' and e.minor < 0 and a.type in ('user', 'hold');
    select coalesce(sum(minor), 0) into refunded from refunds where original_id = new.original_id;
    if refunded + new.minor > least(received, paid) then
        raise exception 'refunds of % would exceed the % paid', new.original_id, least(received, paid)
            using errcode = 'check_violation';
    end if;
    return new;
end $$;

create trigger refunds_fit
    before insert on refunds
    for each row execute function assert_refund_fits();

create or replace function refuse_refund_change()
returns trigger language plpgsql as $$
begin
    raise exception 'refunds is append-only' using errcode = 'check_violation';
end $$;

create trigger refunds_append_only
    before update or delete or truncate on refunds
    for each statement execute function refuse_refund_change();

alter table user_notices drop constraint user_notices_kind_check;
alter table user_notices add constraint user_notices_kind_check
    check (kind in ('withdraw_sent', 'withdraw_rejected', 'refund'));

commit;
