-- The plain orders of a bot without orders of its own (kit/payments/plain),
-- with its wallet. Include it AFTER the engine's schema (payments.SchemaSQL),
-- with the same two placeholders. A bot with its own orders does not use it.

create table pay_orders (
    instance_id text        not null default CURRENT_INSTANCE(),
    id          bigint      generated always as identity,
    user_id     bigint      not null,
    title       text        not null check (char_length(title) between 1 and 200),
    amount      bigint      not null check (amount >= 0),
    currency    text        not null check (currency ~ '^[A-Z]{3,5}$'),
    topup       boolean     not null default false,
    status      text        not null default 'pending' check (status in ('pending', 'paid', 'cancelled')),
    created_at  timestamptz not null default now(),
    primary key (instance_id, id)
);

create table pay_payments (
    instance_id     text        not null default CURRENT_INSTANCE(),
    id              bigint      generated always as identity,
    order_id        bigint      not null,
    method          text        not null,
    status          text        not null check (status in ('pending', 'approved', 'rejected', 'failed', 'refunded')),
    amount_minor    bigint      not null,
    currency        text        not null,
    reference       text        not null default '',
    receipt_file_id text        not null default '',
    receipt_kind    text        not null default '',
    decided_by      bigint      not null default 0,
    created_at      timestamptz not null default now(),
    primary key (instance_id, id),
    foreign key (instance_id, order_id) references pay_orders (instance_id, id)
);

create table wallet_balances (
    instance_id text        not null default CURRENT_INSTANCE(),
    telegram_id bigint      not null,
    currency    text        not null,
    balance     bigint      not null default 0 check (balance >= 0),
    updated_at  timestamptz not null default now(),
    primary key (instance_id, telegram_id, currency)
);

create table wallet_ledger (
    instance_id   text        not null default CURRENT_INSTANCE(),
    id            bigint      generated always as identity,
    telegram_id   bigint      not null,
    currency      text        not null,
    delta         bigint      not null check (delta <> 0),
    balance_after bigint      not null check (balance_after >= 0),
    reason        text        not null,
    payment_id    bigint,
    ref           text        not null default '',
    actor         bigint,
    note          text        not null default '',
    created_at    timestamptz not null default now(),
    primary key (instance_id, id)
);
create unique index wallet_ledger_once on wallet_ledger (instance_id, payment_id, reason) where payment_id is not null;

do $$
declare t text;
begin
    foreach t in array array['pay_orders','pay_payments','wallet_balances','wallet_ledger'] loop
        execute format('alter table %I enable row level security', t);
        execute format('alter table %I force row level security', t);
        execute format('create policy %I on %I using (instance_id = CURRENT_INSTANCE()) with check (instance_id = CURRENT_INSTANCE())', t || '_tenant', t);
    end loop;
end $$;
grant select, insert, update on pay_orders, pay_payments, wallet_balances to APP_ROLE;
grant select, insert on wallet_ledger to APP_ROLE;
grant usage on all sequences in schema public to APP_ROLE;
