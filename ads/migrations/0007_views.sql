-- 0007: view campaigns and per-100 pricing.
--
-- A campaign is now either `join` (a member of a chat, paid by stay) or `view`
-- (an ad shown once to a person, paid per unique view). Both are priced per
-- 100 units, in TON: earned for n units is floor(n × price_per_100 / 100).
--
-- Expand-only: price_minor (per member) stays, unused; price_per_100 is
-- backfilled from it. chat_id and join_url become nullable because a view
-- campaign has neither. Nothing is dropped.

begin;

alter table campaigns
    add column kind          text   not null default 'join' check (kind in ('join', 'view')),
    add column price_per_100 bigint not null default 0 check (price_per_100 >= 0),
    -- The view ad: text, entities, buttons, photo sha (json); null for a join campaign.
    add column creative      jsonb;
update campaigns set price_per_100 = price_minor * 100 where kind = 'join' and price_per_100 = 0;
alter table campaigns alter column chat_id drop not null;
alter table campaigns alter column join_url drop not null;
alter table campaigns add constraint campaigns_kind_shape check (
    (kind = 'join' and chat_id is not null and join_url is not null)
    or (kind = 'view' and chat_id is null and creative is not null));
-- Prices are TON only; rows that predate the rule are relabelled by 0005.
alter table campaigns add constraint campaigns_ton_only check (price_asset = 'TON') not valid;

-- A view creative's photo, addressed by the sha256 of the stored (re-encoded
-- JPEG) bytes. Bounded at the database as well as in the service.
create table creative_images (
    sha        text  primary key check (sha ~ '^[0-9a-f]{64}$'),
    bytes      bytea not null check (octet_length(bytes) between 1 and 1048576),
    created_at timestamptz not null default now()
);

-- One row per (campaign, person) on the whole platform: the first bot that
-- showed the ad gets the view, a later report is a conflict and is ignored.
-- flagged views tripped a per-bot sanity cap: recorded for the trust score,
-- never paid.
create table views (
    campaign_id bigint      not null references campaigns(id) on delete cascade,
    user_id     bigint      not null,
    instance    text        not null,
    message_id  bigint      not null default 0,
    at          timestamptz not null,
    flagged     boolean     not null default false,
    primary key (campaign_id, user_id)
);
create index views_by_instance on views (instance, at);
create index views_by_user_day on views (instance, user_id, at);

-- What has been settled for the views a bot showed of one campaign, so a
-- settlement pays only the difference and a replay pays nothing.
create table view_payouts (
    campaign_id bigint not null references campaigns(id) on delete cascade,
    instance    text   not null,
    paid_minor  bigint not null default 0 check (paid_minor >= 0),
    primary key (campaign_id, instance)
);

commit;
