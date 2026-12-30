-- 0004: what the customer console needs.
--
-- Free plans, renewal purchases, the renter's settings on a purchase, what an
-- instance is called and how many platform buttons it carries, and top-up
-- requests. Every constraint from 0001 that this loosens is loosened by
-- exactly the case it now has to allow, and no further.

begin;

-- ── free plans ─────────────────────────────────────────────────────────────
alter table plans add column free boolean not null default false;
alter table plans drop constraint plans_price_minor_check;
alter table plans add constraint plans_price_minor_check
    check ((free and price_minor = 0) or (not free and price_minor > 0));

-- A product's blurb for the console's catalogue.
alter table products add column description text not null default '';

-- ── purchases ──────────────────────────────────────────────────────────────
create type purchase_kind as enum ('new', 'renewal');

alter table purchases
    add column kind purchase_kind not null default 'new',
    add column free boolean not null default false,
    add column renews_subscription_id text references subscriptions(id),
    add column title    text not null default '',
    add column username text not null default '',
    -- The renter's product settings (bot token among them), AES-256-GCM
    -- under creator's settings key. Null for a renewal, which has none.
    add column settings_enc bytea;

alter table purchases drop constraint purchases_price_minor_check;
alter table purchases add constraint purchases_price_minor_check
    check ((free and price_minor = 0) or (not free and price_minor > 0));

-- A renewal is provisioned by nothing: it completes without an instance of
-- its own, because the instance it extends already exists.
alter table purchases drop constraint provisioned_purchases_carry_an_instance;
alter table purchases add constraint provisioned_purchases_carry_an_instance
    check (kind = 'renewal' or state not in ('provisioning', 'completed') or instance_id is not null);
alter table purchases drop constraint provisioned_purchases_carry_a_server;
alter table purchases add constraint provisioned_purchases_carry_a_server
    check (kind = 'renewal' or state not in ('provisioning', 'completed') or server_id is not null);
alter table purchases add constraint renewals_name_what_they_renew
    check ((kind = 'renewal') = (renews_subscription_id is not null));

create index purchases_by_user on purchases (user_id, created_at desc);

-- ── instances ──────────────────────────────────────────────────────────────
alter table instances
    add column title    text not null default '',
    add column username text not null default '',
    -- How many membership buttons the platform owns on this instance. Set
    -- from the plan at completion (free → 1) and changed per instance by an
    -- operator. A free instance is never below one: that is the deal.
    add column platform_slots int not null default 0 check (platform_slots between 0 and 10),
    add column free boolean not null default false,
    -- Where the instance's admin panel listens, as agentmanager reported it.
    -- Internal network only; the hub proxies to it.
    add column admin_url text not null default '';
alter table instances add constraint free_instances_keep_a_platform_slot
    check (not free or platform_slots >= 1);

-- ── top-ups ────────────────────────────────────────────────────────────────
--
-- A request to add money to a wallet. Creator does not touch the money: an
-- operator approves the request and the wallet is credited then (wallet/v1
-- transfer from the platform's treasury party). The request is the paper
-- trail: who asked, how much, by what method, and who decided.
create type topup_state as enum ('pending', 'approved', 'rejected');

create table topups (
    id           bigint generated always as identity primary key,
    user_id      text   not null check (user_id <> ''),
    amount_minor bigint not null check (amount_minor > 0),
    amount_asset text   not null check (amount_asset <> ''),
    method       text   not null check (method <> ''),
    reference    text   not null default '',
    state        topup_state not null default 'pending',
    note         text   not null default '',
    decided_by   text   not null default '',
    decided_at   timestamptz,
    -- The wallet transfer's idempotency key, derived from the id, so an
    -- approval retried after a crash credits once.
    created_at   timestamptz not null default now(),
    constraint decided_topups_say_when check ((state = 'pending') = (decided_at is null))
);
create index topups_pending on topups (created_at) where state = 'pending';
create index topups_by_user on topups (user_id, created_at desc);

commit;
