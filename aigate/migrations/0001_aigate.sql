-- 0001_aigate.sql — the AI service's schema. The runner wraps the file in a
-- transaction and the file is expand-only. No column holds message text.

do $$
begin
    if not exists (select 1 from pg_roles where rolname = 'aigate_app') then
        create role aigate_app nologin;
    end if;
end $$;

-- One row: the operator's switches and money rules. It starts closed: no rate
-- and a ceiling of zero.
create table settings (
    one                  boolean primary key default true check (one),
    enabled              boolean     not null default false,
    markup_bp            bigint      not null default 13000 check (markup_bp >= 10000),
    rate_nusd_per_ton    bigint      not null default 0 check (rate_nusd_per_ton >= 0),
    rate_set_at          timestamptz not null default to_timestamp(0),
    rate_ttl_s           bigint      not null default 3600 check (rate_ttl_s > 0),
    day_ceiling_nusd     bigint      not null default 0 check (day_ceiling_nusd >= 0),
    requests_per_minute  bigint      not null default 30 check (requests_per_minute > 0)
);
insert into settings (one) values (true);

create table models (
    alias             text    primary key,
    upstream          text    not null,
    model             text    not null,
    fallback_upstream text    not null default '',
    fallback_model    text    not null default '',
    in_nusd_mtok      bigint  not null check (in_nusd_mtok > 0),
    out_nusd_mtok     bigint  not null check (out_nusd_mtok > 0),
    max_output        integer not null check (max_output > 0),
    enabled           boolean not null default false
);

-- The owner's switch per bot. key_hash is SHA-256 of the instance key.
create table instances (
    instance    text primary key,
    key_hash    bytea       not null,
    enabled     boolean     not null default false,
    daily_limit bigint      not null default 0 check (daily_limit >= 0),
    updated_at  timestamptz not null default now()
);

-- One row per idempotency key.
create table requests (
    instance       text        not null,
    key            text        not null,
    payer          text        not null,
    fingerprint    bytea       not null,
    state          text        not null default 'pending' check (state in ('pending', 'done', 'failed', 'lost')),
    day            date        not null,
    reserved_price bigint      not null check (reserved_price > 0),
    reserved_cost  bigint      not null check (reserved_cost >= 0),
    hold_id        text        not null,
    model          text        not null,
    rate_nusd      bigint      not null,
    markup_bp      bigint      not null,
    created_at     timestamptz not null,
    primary key (instance, key)
);
create index requests_pending on requests (created_at) where state = 'pending';

-- Wallet holds shared by a payer's calls. used + reserved never passes amount.
create table holds (
    id         text        primary key,
    payer      text        not null,
    amount     bigint      not null check (amount > 0),
    used       bigint      not null default 0 check (used >= 0),
    reserved   bigint      not null default 0 check (reserved >= 0),
    captured   bigint      not null default 0 check (captured >= 0),
    state      text        not null check (state in ('opening', 'open', 'closing', 'closed', 'void')),
    opened_at  timestamptz not null,
    constraint holds_within_amount check (used + reserved <= amount)
);
create index holds_payer_open on holds (payer) where state = 'open';
create index holds_unsettled on holds (state) where state in ('opening', 'open', 'closing');

-- The append-only usage ledger. kind 'charge' is billed to the payer; 'lost'
-- is upstream spend the platform bears (price 0).
create table ledger (
    id             bigint generated always as identity primary key,
    instance       text        not null,
    key            text        not null,
    payer          text        not null,
    kind           text        not null check (kind in ('charge', 'lost')),
    model          text        not null,
    upstream       text        not null default '',
    upstream_model text        not null default '',
    input_tokens   bigint      not null default 0,
    output_tokens  bigint      not null default 0,
    cost_nusd      bigint      not null check (cost_nusd >= 0),
    rate_nusd      bigint      not null,
    markup_bp      bigint      not null,
    price          bigint      not null check (price >= 0),
    hold_id        text        not null,
    day            date        not null,
    created_at     timestamptz not null,
    unique (instance, key),
    check (kind = 'charge' or price = 0)
);
create index ledger_payer_day on ledger (payer, day);
create index ledger_hold on ledger (hold_id);

create function ledger_is_append_only() returns trigger language plpgsql as $$
begin
    raise exception 'ledger is append-only';
end $$;
create trigger ledger_no_change before update or delete on ledger
    for each row execute function ledger_is_append_only();

-- Counters that make the limits atomic.
create table day_spend (
    day       date   primary key,
    cost_nusd bigint not null default 0
);
create table payer_day (
    payer text   not null,
    day   date   not null,
    price bigint not null default 0,
    primary key (payer, day)
);
create table minute_count (
    instance text        not null,
    minute   timestamptz not null,
    n        bigint      not null default 0,
    primary key (instance, minute)
);

create table audit (
    id     bigint generated always as identity primary key,
    at     timestamptz not null default now(),
    actor  text        not null,
    action text        not null,
    target text        not null default ''
);

grant select, insert, update, delete on settings, models, instances, requests, holds,
    day_spend, payer_day, minute_count to aigate_app;
grant select, insert on ledger, audit to aigate_app;
