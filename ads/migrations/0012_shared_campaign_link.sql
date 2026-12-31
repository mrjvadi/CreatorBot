-- 0012: one shared join-request link per campaign, signed click intents,
-- and the join requests decided from them (LAW-ADS-LINK-01).
--
-- A link per (bot, campaign) ran into Telegram's invite-link limits, so a
-- campaign now has ONE private link that creates a join request, shown by
-- every bot. The system makes it (source 'system', named ads:<campaign>) or
-- the advertiser supplies their own (source 'advertiser'); an advertiser's
-- link is 'awaiting_test' — shown to nobody — until a real join request
-- through it, in the campaign's chat, proves it creates requests. A system
-- link is 'making' until the member-bot confirms Telegram made it as a
-- join-request link, then 'active'. Only an active link is shown.
--
-- Which bot brought a person is the click intent: issued on an explicit
-- click in the origin bot, bound to campaign, chat, instance and user for
-- ten minutes, signed for the product and recorded here. A join request
-- consumes the latest valid intent; without one it is recorded pending and
-- pays nobody. Consumption is once per (campaign, chat, user): the other
-- intents are voided, and memberships/counting keep their existing
-- one-row-per-person rule, so nobody is paid twice.
--
-- Expand-only: new tables. campaign_links (the per-bot links) stays for
-- late reports through links already shown; no new ones are made.

begin;

create table campaign_shared_links (
    id           bigint generated always as identity primary key,
    campaign_id  bigint      not null references campaigns(id),
    chat_id      bigint      not null,
    source       text        not null check (source in ('system', 'advertiser')),
    url          text        not null default '', -- '' while a system link is being made
    name         text        not null default '', -- ads:<campaign> for a system link
    bot          text        not null default '', -- the pool bot that made a system link
    state        text        not null check (state in ('making', 'awaiting_test', 'active', 'dropped')),
    error        text        not null default '',
    attempts     int         not null default 0,
    retry_at     timestamptz not null,
    made_at      timestamptz,
    missing_since timestamptz, -- its maker is not reported able to invite
    verified_at  timestamptz, -- a real join request proved an advertiser link
    active_at    timestamptz, -- first shown to bots
    dropped_at   timestamptz,
    revoked_at   timestamptz, -- system links only; an advertiser's is theirs
    created_at   timestamptz not null default now(),
    updated_at   timestamptz not null default now(),
    check (source = 'advertiser' or name <> ''),
    check (state <> 'active' or url <> ''),
    check (state <> 'awaiting_test' or (source = 'advertiser' and url <> ''))
);
-- One live shared link per campaign, and one campaign per live link URL:
-- the same advertiser link cannot be registered to two campaigns or chats.
create unique index campaign_shared_links_one_live
    on campaign_shared_links (campaign_id) where dropped_at is null;
create unique index campaign_shared_links_one_url
    on campaign_shared_links (url) where dropped_at is null and url <> '';
create index campaign_shared_links_to_make
    on campaign_shared_links (retry_at) where dropped_at is null and state = 'making';
create index campaign_shared_links_to_revoke
    on campaign_shared_links (retry_at) where dropped_at is not null and revoked_at is null and source = 'system' and url <> '';

create table join_intents (
    id          bigint generated always as identity primary key,
    campaign_id bigint      not null references campaigns(id),
    chat_id     bigint      not null,
    instance    text        not null check (instance <> ''), -- the origin bot
    kind        text        not null check (kind in ('owned', 'granted')),
    user_id     bigint      not null,
    nonce       text        not null default '', -- the click's own id, from the origin bot
    signature   bytea       not null default '', -- ads' signature over the intent, checked at consumption
    issued_at   timestamptz not null,
    expires_at  timestamptz not null,
    consumed_at timestamptz, -- the join request that used it
    voided_at   timestamptz, -- another click won, or it can no longer count
    created_at  timestamptz not null default now(),
    check (expires_at > issued_at)
);
-- The latest valid intent of a person in a campaign decides. A click's
-- nonce is used once per instance: a replayed click records nothing new,
-- and the same nonce carrying different facts is a forgery.
create unique index join_intents_one_nonce
    on join_intents (instance, nonce) where nonce <> '';
create index join_intents_by_person
    on join_intents (campaign_id, chat_id, user_id, issued_at desc);

create table join_requests (
    id          bigint generated always as identity primary key,
    campaign_id bigint references campaigns(id), -- null: no campaign's link
    chat_id     bigint      not null,
    user_id     bigint      not null,
    link_url    text        not null,
    link_name   text        not null default '',
    intent_id   bigint references join_intents(id),
    decision    text        not null check (decision in ('approve', 'pending', 'decline')),
    reason      text        not null default '',
    at          timestamptz not null, -- Telegram's time of the request
    created_at  timestamptz not null default now()
);
-- A member-bot retrying the same request gets the recorded decision back:
-- never decided, consumed or counted twice.
create unique index join_requests_once on join_requests (chat_id, user_id, link_url, at);
create index join_requests_by_campaign on join_requests (campaign_id, at);

commit;
