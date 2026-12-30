-- 0027: resource packages (PACKAGES.md sections 1-3).
--
-- Expand-only. A customer buys a PACKAGE (bots / RAM / CPU, in TON or free)
-- and creates bots inside it. Nothing that exists changes: single-bot plans,
-- purchases, subscriptions and instances keep working as before.
--
-- Shape:
--   package_plans   what is for sale (price and term immutable, like plans)
--   package_orders  the money path of buying or renewing one (hold/capture,
--                   keyed by the order id, refused/failed = nothing charged)
--   packages        a bought package: a term, with no instance of its own
--   a bot inside a package is an ordinary purchase -> subscription -> instance
--   whose subscription mirrors the package's term (subscriptions.package_id).
--   So expiry, grace, notices, token swaps, versions and domains all keep
--   working through the machinery that already exists: every one of them
--   reaches an instance through its own one subscription.
--
-- Quota is ACCOUNTING (default 60 MB per bot), not the container's hard limit.
-- The numbers are copied onto the purchase and the instance when a bot is
-- created, so changing a product's number later never changes what an existing
-- bot already counts for.

begin;

alter table products
    add column quota_mb         int not null default 60  check (quota_mb > 0),
    add column quota_cpu_millis int not null default 100 check (quota_cpu_millis > 0);

create table package_plans (
    id          text primary key,
    title       text not null check (title <> ''),
    free        boolean not null default false,
    price_minor bigint not null,
    price_asset text   not null,                       -- 'TON', or '-' for free (as plans)
    term_days   int    not null check (term_days between 1 and 3650),
    renewable   boolean not null default true,
    grace_period_days int not null default 0 check (grace_period_days between 0 and 90),
    max_bots    int    not null check (max_bots between 1 and 1000),
    ram_mb      int    not null check (ram_mb >= 1),
    cpu_millis  int    not null check (cpu_millis >= 1),
    products    text[] not null default '{}',          -- product ids; empty = every product
    server_tags text[] not null default '{}',          -- as plans.server_tags
    max_per_user int check (max_per_user is null or max_per_user >= 1),
    archived    boolean not null default false,
    created_at  timestamptz not null default now(),
    constraint package_free_or_priced check (
        (free and price_minor = 0 and price_asset = '-') or (not free and price_minor > 0 and price_asset = 'TON')),
    constraint package_tags_clean check (array_position(server_tags, '') is null and array_position(products, '') is null)
);

create or replace function assert_package_plan_is_never_edited()
returns trigger language plpgsql as $$
begin
    if new.price_minor is distinct from old.price_minor
       or new.price_asset is distinct from old.price_asset
       or new.free is distinct from old.free
       or new.term_days is distinct from old.term_days
       or new.max_bots is distinct from old.max_bots
       or new.ram_mb is distinct from old.ram_mb
       or new.cpu_millis is distinct from old.cpu_millis then
        raise exception 'package plan %: price, term and limits are immutable — archive it and publish a new one', old.id
            using errcode = 'check_violation';
    end if;
    return new;
end $$;
create trigger package_plans_are_immutable before update on package_plans
    for each row execute function assert_package_plan_is_never_edited();

create table packages (
    id          text primary key,
    user_id     text not null check (user_id <> ''),
    plan_id     text not null references package_plans(id),
    started_at  timestamptz not null,
    expires_at  timestamptz not null,
    grace_until timestamptz not null,
    renewals    int not null default 0 check (renewals >= 0),
    cancelled_at timestamptz,
    created_at  timestamptz not null default now(),
    constraint package_term_runs_forward check (expires_at > started_at),
    constraint package_grace_not_before_term check (grace_until >= expires_at)
);
create index packages_user_idx on packages (user_id, started_at desc);

create type package_order_state as enum ('requested', 'held', 'completed', 'refused', 'failed');

create table package_orders (
    id          text primary key,
    user_id     text not null check (user_id <> ''),
    plan_id     text not null references package_plans(id),
    kind        text not null default 'new' check (kind in ('new', 'renewal')),
    free        boolean not null default false,
    price_minor bigint not null,
    price_asset text   not null,
    state       package_order_state not null default 'requested',
    package_id  text references packages(id),         -- the package it created, or the one it renews
    failure     text,
    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now(),
    constraint order_free_or_priced check ((free and price_minor = 0) or (not free and price_minor > 0)),
    constraint completed_order_names_a_package check (state <> 'completed' or package_id is not null),
    constraint a_renewal_names_its_package check (kind <> 'renewal' or package_id is not null),
    constraint ended_orders_say_why check (state not in ('refused', 'failed') or failure is not null)
);
create trigger package_orders_touch before update on package_orders
    for each row execute function touch_updated_at();
create index package_orders_open on package_orders (state, updated_at) where state in ('requested', 'held');
-- A double tap must not open a second hold: one open buy per user and plan,
-- one open renewal per package.
create unique index package_orders_one_open_buy on package_orders (user_id, plan_id)
    where kind = 'new' and state in ('requested', 'held');
create unique index package_orders_one_open_renewal on package_orders (package_id)
    where kind = 'renewal' and state in ('requested', 'held');

alter table subscriptions add column package_id text references packages(id);
alter table instances
    add column package_id       text references packages(id),
    add column quota_mb         int not null default 0 check (quota_mb >= 0),
    add column quota_cpu_millis int not null default 0 check (quota_cpu_millis >= 0);
alter table purchases
    add column package_id       text references packages(id),
    add column quota_mb         int not null default 0 check (quota_mb >= 0),
    add column quota_cpu_millis int not null default 0 check (quota_cpu_millis >= 0),
    add constraint package_bots_are_new_bots check (package_id is null or kind = 'new');
-- One in-flight purchase per user and plan keeps a double tap from opening a
-- second hold. A package bot costs nothing and every one of them shares the
-- same hidden plan, so the rule would forbid creating two bots in a row; its
-- real guards are the one-bot-one-name index and the package's quota lock.
drop index purchases_one_in_flight_per_plan;
create unique index purchases_one_in_flight_per_plan on purchases (user_id, plan_id)
    where state in ('requested', 'held', 'provisioning') and package_id is null;
-- Postgres reports the first unique index (by creation order) a row violates;
-- the double-tap answer ("this plan is in progress") relies on per_plan being
-- checked before per_bot, so per_bot is recreated, unchanged, after it.
drop index purchases_one_in_flight_per_bot;
create unique index purchases_one_in_flight_per_bot
    on purchases (lower(username))
    where kind = 'new' and username <> '' and state in ('requested', 'held', 'provisioning')
      and not name_check_exempt;
create index instances_package_idx on instances (package_id) where package_id is not null;
create index purchases_package_idx on purchases (package_id) where package_id is not null;

-- The backstop for the quota: whoever writes a package bot's reservation (a
-- purchase) must hold the package row's lock and fit in what is left. creator's
-- own code does the same check first to give a reason; this is what makes two
-- tabs, or any other writer, unable to exceed the limit.
create or replace function assert_package_has_room()
returns trigger language plpgsql as $$
declare
    pk record;
    used_bots int;
    used_ram  bigint;
    used_cpu  bigint;
begin
    if new.package_id is null then
        return new;
    end if;
    select p.id, pp.max_bots, pp.ram_mb, pp.cpu_millis into pk
      from packages p join package_plans pp on pp.id = p.plan_id
     where p.id = new.package_id for update of p;
    select count(*), coalesce(sum(quota_mb), 0), coalesce(sum(quota_cpu_millis), 0)
      into used_bots, used_ram, used_cpu
      from (
        select quota_mb, quota_cpu_millis from instances
         where package_id = new.package_id and desired <> 'removed'
        union all
        select quota_mb, quota_cpu_millis from purchases
         where package_id = new.package_id and kind = 'new'
           and state in ('requested', 'held', 'provisioning') and id <> new.id
      ) u;
    if used_bots + 1 > pk.max_bots or used_ram + new.quota_mb > pk.ram_mb or used_cpu + new.quota_cpu_millis > pk.cpu_millis then
        raise exception 'package % has no room for another bot', new.package_id
            using errcode = 'check_violation', constraint = 'package_has_room';
    end if;
    return new;
end $$;
create trigger purchases_package_has_room before insert on purchases
    for each row when (new.package_id is not null) execute function assert_package_has_room();

commit;
