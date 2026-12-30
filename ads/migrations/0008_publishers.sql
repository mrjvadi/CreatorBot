-- 0008: channel and group publishers, and platform-wide verification.
--
-- People who own a Telegram channel or group (but no bot) earn from join
-- campaigns: the platform's member-bot (channels) or group watcher (groups)
-- posts the ad, the advertiser's member-bot counts the joins that came through
-- a named invite link, and the ads service pays the chat's owner. Every source
-- (bot, channel, group) and every user is scored by the same verification code
-- (internal/trust); a source's quality multiplier q moves gradually.
--
-- Expand-only: new columns have defaults, new tables, nothing dropped.

begin;

alter table campaigns
    add column publishers boolean not null default false,
    add column post_hours int     not null default 0 check (post_hours between 0 and 168);

-- Per-join facts the verification reads: when the shown link was posted, when
-- the person joined (Telegram's time), the link's name, which kind of source
-- brought them, whether the account looked thin, and why a row pays nobody.
alter table memberships
    add column posted_at   timestamptz,
    add column clicked_at  timestamptz,
    add column link        text    not null default '',
    add column via         text    not null default 'bot' check (via in ('bot', 'chan', 'grp')),
    add column thin        boolean not null default false,
    add column void_reason text    not null default '';
create index memberships_by_user on memberships (user_id);
create index memberships_by_via on memberships (via) where via <> 'bot';

alter table settings
    add column publisher_daily_cap int not null default 0 check (publisher_daily_cap between 0 and 50),
    add column group_min_score     int not null default 0 check (group_min_score between 0 and 100);

create table publisher_chats (
    chat_id         bigint primary key,
    kind            text    not null check (kind in ('channel', 'group')),
    title           text    not null default '',
    username        text    not null default '',
    owner           bigint  not null check (owner > 0),
    members         int     not null default 0 check (members >= 0),
    state           text    not null check (state in ('measuring', 'review', 'active', 'disabled', 'banned', 'suspicious')),
    rate_minor      bigint  not null default 0 check (rate_minor >= 0),
    rate_asset      text    not null default 'TON',
    tier            text    not null default '',
    score           int     not null default 0 check (score between 0 and 100),
    q               double precision not null default 1 check (q between 0 and 1),
    approval        text    not null default 'manual' check (approval in ('manual', 'auto')),
    windows         jsonb   not null default '[]',
    daily_cap       int     not null default 3 check (daily_cap between 0 and 50),
    bot             text    not null default '',
    can_post        boolean not null default false,
    can_delete      boolean not null default false,
    measuring_since timestamptz,
    scored_at       timestamptz,
    created_at      timestamptz not null default now(),
    last_seen       timestamptz
);
create index publisher_chats_by_owner on publisher_chats (owner);
create index publisher_chats_by_state on publisher_chats (state);

create table publisher_samples (
    chat_id bigint      not null,
    at      timestamptz not null,
    members int         not null check (members >= 0),
    primary key (chat_id, at)
);

-- The group watcher's latest daily report (counts and ratios, never text).
create table group_reports (
    chat_id bigint primary key,
    day     date   not null,
    score   int    not null check (score between 0 and 100),
    report  jsonb  not null,
    at      timestamptz not null default now()
);

create table publisher_links (
    campaign_id bigint not null references campaigns(id) on delete cascade,
    chat_id     bigint not null,
    name        text   not null,
    url         text   not null check (url like 'https://t.me/%'),
    expires_at  timestamptz,
    revoked_at  timestamptz,
    created_at  timestamptz not null default now(),
    primary key (campaign_id, chat_id)
);

-- One ad of one campaign in one chat, ever: the unique key is what keeps a
-- restart from posting twice.
create table publisher_posts (
    id             bigint generated always as identity primary key,
    campaign_id    bigint not null references campaigns(id) on delete cascade,
    chat_id        bigint not null,
    state          text   not null default 'pending' check (state in ('pending', 'asking', 'posted', 'removed', 'skipped')),
    message_id     int    not null default 0,
    ask_id         text   not null default '',
    ask_expires_at timestamptz,
    posted_at      timestamptz,
    expires_at     timestamptz not null,
    removed_at     timestamptz,
    reason         text   not null default '',
    created_at     timestamptz not null default now(),
    unique (campaign_id, chat_id)
);
create index publisher_posts_open on publisher_posts (state) where state in ('pending', 'asking', 'posted');
create index publisher_posts_by_chat on publisher_posts (chat_id, created_at);

create table group_tiers (
    key        text primary key check (key = lower(key) and key !~ '[ ./]'),
    title      text   not null,
    min_score  int    not null check (min_score between 0 and 100),
    rate_minor bigint not null check (rate_minor >= 0),
    rate_asset text   not null default 'TON'
);
insert into group_tiers (key, title, min_score, rate_minor) values
    ('bronze', 'Bronze', 50, 200000000),
    ('silver', 'Silver', 65, 400000000),
    ('gold',   'Gold',   80, 700000000);

-- One row per source per day: the score, its label, q and why.
create table source_scores (
    source  text not null,
    day     date not null,
    score   int  not null check (score between 0 and 100),
    label   text not null,
    q       double precision not null check (q between 0 and 1),
    reasons jsonb not null default '[]',
    primary key (source, day)
);

create table bans (
    id        bigint generated always as identity primary key,
    target    text   not null check (target in ('user', 'chat')),
    target_id bigint not null,
    by        text   not null,
    reason    text   not null default '',
    at        timestamptz not null default now(),
    active    boolean not null default true,
    lifted_by text   not null default '',
    lifted_at timestamptz,
    voided    int    not null default 0
);
create unique index bans_one_active on bans (target, target_id) where active;

-- Append-only: a line is never changed or removed.
create table audit_events (
    id         bigint generated always as identity primary key,
    at         timestamptz not null,
    kind       text   not null,
    actor      text   not null,
    campaign   bigint not null default 0,
    chat       bigint not null default 0,
    user_id    bigint not null default 0,
    source     text   not null default '',
    amount     bigint,
    asset      text   not null default '',
    wallet_key text   not null default '',
    detail     text   not null default ''
);
create index audit_by_campaign on audit_events (campaign, id desc) where campaign <> 0;
create index audit_by_chat on audit_events (chat, id desc) where chat <> 0;
create index audit_by_user on audit_events (user_id, id desc) where user_id <> 0;

create function audit_events_immutable() returns trigger language plpgsql as $$
begin
    raise exception 'audit_events is append-only';
end $$;
create trigger audit_events_no_change before update or delete on audit_events
    for each row execute function audit_events_immutable();

commit;
