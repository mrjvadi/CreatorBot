-- 0001: the ads service.
--
-- What the platform sells (campaigns: a sponsor's chat at a price per
-- member), how each kind of bot converts (categories with a rate), the
-- pricing policy (tiers by stay, the fee), which campaign sits in which
-- seat of which bot (placements), who joined what through which bot and
-- how long they stayed (memberships), and what was paid (settlements).

begin;

create table categories (
    id          text primary key check (id = lower(id) and id !~ '[ ./]'),
    title       text not null check (title <> ''),
    description text not null default '',
    rate_bps    int  not null check (rate_bps between 0 and 20000),
    archived    boolean not null default false,
    created_at  timestamptz not null default now()
);
insert into categories (id, title, description, rate_bps)
    values ('general', 'General', 'Any channel not in a more specific category', 10000);

create table campaigns (
    id          bigint generated always as identity primary key,
    chat_id     bigint not null unique,
    title       text   not null check (title <> ''),
    join_url    text   not null check (join_url like 'https://t.me/%' or join_url like 'tg://%'),
    price_minor bigint not null check (price_minor >= 0),
    price_asset text   not null check (price_asset <> ''),
    main        boolean not null default false,
    active      boolean not null default true,
    created_at  timestamptz not null default now()
);
-- One main sponsor at a time.
create unique index campaigns_one_main on campaigns (main) where main;

-- The policy is one row. Tiers are stored as they are edited, as JSON;
-- the service validates them before writing and re-validates on read.
create table settings (
    id       int primary key default 1 check (id = 1),
    fee_bps  int  not null default 1500 check (fee_bps between 0 and 10000),
    asset    text not null default 'CREDIT',
    tiers    jsonb not null
);
insert into settings (tiers) values (
    '[{"min_stay_s":60,"share_bps":1000},{"min_stay_s":3600,"share_bps":2500},
      {"min_stay_s":86400,"share_bps":5000},{"min_stay_s":259200,"share_bps":7500},
      {"min_stay_s":604800,"share_bps":10000}]'::jsonb);

-- What the ads service knows about a bot: from creator (owner, plan), from
-- the bot itself (how many seats it grants), and its category.
create table instances (
    instance       text primary key,
    owner          text not null default '',
    free           boolean not null default false,
    platform_slots int  not null default 0,
    offered        int  not null default 0 check (offered between 0 and 10),
    category       text not null default 'general' references categories(id),
    refreshed_at   timestamptz,
    created_at     timestamptz not null default now()
);

-- Which campaign sits in which seat of which bot, and whose seat it is.
create table placements (
    instance   text   not null references instances(instance) on delete cascade,
    seat       int    not null check (seat >= 0),
    chat_id    bigint not null references campaigns(chat_id),
    kind       text   not null check (kind in ('owned', 'granted')),
    updated_at timestamptz not null default now(),
    primary key (instance, seat)
);
create index placements_by_chat on placements (instance, chat_id);

-- One row per bot, chat and person: joined when first seen inside, left
-- when first seen out after that, last_seen the last time seen inside.
-- kind is the seat's kind at the time (a renter is paid for granted seats
-- only); paid_minor is what has been settled for this row so far.
create table memberships (
    instance   text   not null,
    chat_id    bigint not null,
    user_id    bigint not null,
    kind       text   not null check (kind in ('owned', 'granted')),
    joined_at  timestamptz,
    left_at    timestamptz,
    last_seen  timestamptz,
    first_seen timestamptz not null,
    paid_minor bigint not null default 0 check (paid_minor >= 0),
    primary key (instance, chat_id, user_id)
);
create index memberships_open on memberships (instance) where joined_at is not null and left_at is null;
create index memberships_by_chat on memberships (chat_id);

create table settlements (
    id          bigint generated always as identity primary key,
    day         date   not null,
    instance    text   not null,
    owner       text   not null check (owner <> ''),
    members     int    not null default 0,
    gross_minor bigint not null check (gross_minor >= 0),
    fee_minor   bigint not null check (fee_minor >= 0 and fee_minor <= gross_minor),
    asset       text   not null,
    state       text   not null default 'pending' check (state in ('pending', 'paid')),
    created_at  timestamptz not null default now(),
    paid_at     timestamptz,
    unique (instance, day)
);
create index settlements_pending on settlements (created_at) where state = 'pending';

commit;
