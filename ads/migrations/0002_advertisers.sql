-- 0002: advertisers.
--
-- A campaign is no longer only the platform's: anyone may propose their
-- channel with a price per member and a budget, an operator approves, the
-- budget is escrowed in the ads account, and payouts draw on it until it
-- runs out. The platform's own campaigns (advertiser = '') keep no budget:
-- they are the platform paying its renters out of its own pocket.

begin;

create type campaign_state as enum ('pending', 'active', 'paused', 'rejected', 'exhausted', 'deleted');

alter table campaigns
    add column advertiser     text not null default '',
    add column state          campaign_state not null default 'active',
    add column budget_minor   bigint not null default 0 check (budget_minor >= 0),
    add column spent_minor    bigint not null default 0 check (spent_minor >= 0),
    add column refunded_minor bigint not null default 0 check (refunded_minor >= 0),
    add column note           text not null default '',
    add column decided_by     text not null default '',
    add column decided_at     timestamptz,
    -- The advertiser's idempotency key for the proposal: the same form
    -- submitted twice is one campaign.
    add column create_key     text;
-- active is now derived from state; keep the column in step for old rows.
update campaigns set state = case when active then 'active' else 'paused' end::campaign_state;
alter table campaigns drop column active;
-- An advertiser's campaign never spends past its budget; the platform's own
-- (no advertiser) has no budget to run out of.
alter table campaigns add constraint spend_within_budget
    check (advertiser = '' or spent_minor <= budget_minor);
create index campaigns_by_advertiser on campaigns (advertiser, id desc) where advertiser <> '';
create index campaigns_pending on campaigns (id) where state = 'pending';
create unique index campaigns_one_per_key on campaigns (advertiser, create_key) where create_key is not null;

-- Every top-up of a campaign's budget, keyed so a retried funding lands
-- once (the wallet replays the transfer; this row refuses the second insert).
create table funds (
    campaign_id bigint not null references campaigns(id) on delete cascade,
    key         text   not null,
    user_id     text   not null,
    minor       bigint not null check (minor > 0),
    created_at  timestamptz not null default now(),
    primary key (campaign_id, key)
);

-- What each settlement drew from each campaign, so a budget is exact.
create table settlement_spend (
    settlement_id bigint not null references settlements(id) on delete cascade,
    campaign_id   bigint not null references campaigns(id),
    minor         bigint not null check (minor >= 0),
    primary key (settlement_id, campaign_id)
);

commit;
