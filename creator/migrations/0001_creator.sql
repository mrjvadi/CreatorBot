-- 0001_creator.sql — creator's schema.
--
-- Same principle as the wallet: the rules that must never be broken live in the
-- database, not only in Go, because the service is not the only thing that can
-- write here.
--
-- What the database refuses:
--
--   * a plan priced at zero or below, or with no term
--   * a plan selling a version of a different product
--   * a subscription whose grace ends before its term does
--   * a purchase in a state its fields do not support — completed without a
--     subscription, provisioning without an instance
--   * two live purchases of the same plan by the same user
--   * an instance placed on a server that does not exist
--   * a price in a bare number: every price names its asset

begin;

-- ── products and versions ─────────────────────────────────────────────────

create table products (
    id         text        primary key,
    slug       text        not null unique check (slug = lower(slug) and slug !~ '[ ._/]'),
    title      text        not null check (title <> ''),
    archived   boolean     not null default false,
    created_at timestamptz not null default now()
);

create table product_versions (
    id         text        primary key,
    product_id text        not null references products(id),
    version    text        not null check (version <> ''),

    -- creator references an approved artifact; it never builds, stores or
    -- approves one, and it never decides what an image contains.
    artifact_ref text      not null check (artifact_ref <> ''),

    released   boolean     not null default false,
    created_at timestamptz not null default now(),

    unique (product_id, version)
);

-- ── plans ─────────────────────────────────────────────────────────────────

create table plans (
    id         text not null primary key,
    product_id text not null references products(id),
    version_id text not null references product_versions(id),
    title      text not null check (title <> ''),

    -- A price is minor units plus the asset that gives them meaning. Storing
    -- the asset beside the number is what stops 5000000000 from being read as
    -- five TON in one place and five credits in another.
    price_minor bigint not null check (price_minor > 0),
    price_asset text   not null check (price_asset <> ''),

    term_days         int     not null check (term_days between 1 and 3650),
    renewable         boolean not null default true,
    grace_period_days int     not null default 0 check (grace_period_days between 0 and 90),

    archived   boolean     not null default false,
    created_at timestamptz not null default now()
);

create index plans_product_idx on plans (product_id) where not archived;

-- A plan must sell a version of its own product.
create or replace function assert_plan_version_belongs_to_product()
returns trigger language plpgsql as $$
declare
    version_product text;
begin
    select product_id into version_product from product_versions where id = new.version_id;
    if version_product is distinct from new.product_id then
        raise exception 'plan % sells version % which belongs to product %, not %',
            new.id, new.version_id, version_product, new.product_id
            using errcode = 'check_violation';
    end if;
    return new;
end $$;

create trigger plans_version_belongs_to_product
    before insert or update on plans
    for each row execute function assert_plan_version_belongs_to_product();

-- A published price is never edited in place: an existing subscription has to
-- keep saying what it was sold at. Changing a price means archiving the plan
-- and publishing a new one.
create or replace function assert_price_is_never_edited()
returns trigger language plpgsql as $$
begin
    if new.price_minor is distinct from old.price_minor
       or new.price_asset is distinct from old.price_asset
       or new.term_days is distinct from old.term_days then
        raise exception 'plan %: price and term are immutable — archive this plan and publish a new one', old.id
            using errcode = 'check_violation';
    end if;
    return new;
end $$;

create trigger plans_price_is_immutable
    before update on plans
    for each row execute function assert_price_is_never_edited();

-- ── subscriptions ─────────────────────────────────────────────────────────

create type subscription_state as enum ('active', 'grace', 'expired', 'cancelled');

create table subscriptions (
    id      text not null primary key,
    user_id text not null check (user_id <> ''),
    plan_id text not null references plans(id),

    -- The release this subscription was sold. It does not move when the plan
    -- later points at a newer one: a customer keeps the build they bought.
    version_id text not null references product_versions(id),

    started_at  timestamptz not null,
    expires_at  timestamptz not null,

    -- Stored rather than derived, so changing a plan's grace period does not
    -- retroactively move the deadline for subscriptions already sold.
    grace_until timestamptz not null,

    renewals     int not null default 0 check (renewals >= 0),
    cancelled_at timestamptz,

    created_at timestamptz not null default now(),

    constraint term_runs_forward check (expires_at > started_at),
    constraint grace_cannot_end_before_the_term check (grace_until >= expires_at)
);

create index subscriptions_user_idx on subscriptions (user_id);
create index subscriptions_expiry_idx on subscriptions (expires_at) where cancelled_at is null;

-- ── purchases ─────────────────────────────────────────────────────────────

create type purchase_state as enum
    ('requested', 'held', 'provisioning', 'completed', 'refused', 'failed');

create table purchases (
    id      text not null primary key,
    user_id text not null check (user_id <> ''),
    plan_id text not null references plans(id),

    -- Pinned at purchase time, so a release landing mid-flight does not change
    -- what the buyer receives.
    version_id text not null references product_versions(id),

    -- Pinned too: a price change between the quote and the capture must not
    -- charge the buyer something they never agreed to.
    price_minor bigint not null check (price_minor > 0),
    price_asset text   not null check (price_asset <> ''),

    state purchase_state not null default 'requested',

    subscription_id text references subscriptions(id),
    instance_id     text,
    failure         text,

    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),

    -- A state and the fields it implies have to arrive together. Without these
    -- a completed purchase could exist with no subscription — a customer who
    -- paid and holds nothing — and nothing would notice.
    constraint completed_purchases_carry_a_subscription
        check (state <> 'completed' or subscription_id is not null),
    constraint provisioned_purchases_carry_an_instance
        check (state not in ('provisioning', 'completed') or instance_id is not null),
    constraint unfinished_purchases_have_no_subscription
        check (state = 'completed' or subscription_id is null),
    constraint ended_purchases_say_why
        check (state not in ('refused', 'failed') or failure is not null)
);

create index purchases_state_idx on purchases (state, updated_at)
    where state in ('requested', 'held', 'provisioning');

-- One live purchase of a plan per user. A second tab, or an impatient
-- double-tap, must not open a second hold against the same balance.
create unique index purchases_one_in_flight_per_plan
    on purchases (user_id, plan_id)
    where state in ('requested', 'held', 'provisioning');

create or replace function touch_updated_at()
returns trigger language plpgsql as $$
begin
    new.updated_at = now();
    return new;
end $$;

create trigger purchases_touch_updated_at
    before update on purchases
    for each row execute function touch_updated_at();

-- ── servers and instances ─────────────────────────────────────────────────

create table servers (
    id             text        primary key,
    region         text        not null default '',
    capacity       int         not null check (capacity >= 0),
    memory_free_mb bigint      not null default 0,
    draining       boolean     not null default false,
    last_seen      timestamptz,
    created_at     timestamptz not null default now()
);

create type instance_desired  as enum ('running', 'stopped', 'removed');
create type instance_observed as enum
    ('unknown', 'provisioning', 'running', 'stopped', 'failed', 'gone');

create table instances (
    id              text not null primary key,
    subscription_id text not null references subscriptions(id),
    product_id      text not null references products(id),
    version_id      text not null references product_versions(id),

    -- Null until placement has chosen a server.
    server_id text references servers(id),

    desired  instance_desired  not null default 'running',
    observed instance_observed not null default 'unknown',

    -- When the report arrived. Null means nothing has been heard, which is not
    -- the same as "fine".
    observed_at    timestamptz,
    failure_reason text,

    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),

    constraint an_observation_has_a_time
        check ((observed = 'unknown') = (observed_at is null))
);

create index instances_subscription_idx on instances (subscription_id);
create index instances_server_idx on instances (server_id);

-- A subscription has one instance at a time. Two would mean two containers
-- billed as one.
create unique index instances_one_live_per_subscription
    on instances (subscription_id)
    where desired <> 'removed';

create trigger instances_touch_updated_at
    before update on instances
    for each row execute function touch_updated_at();

-- ── views an operator actually asks for ───────────────────────────────────

-- Purchases stuck mid-flight: money held and not settled, which is worse than
-- either outcome. The buyer can neither use the thing nor spend the funds.
create or replace function stuck_purchases(older_than interval)
returns table (id text, user_id text, state purchase_state, stuck_for interval)
language sql stable as $$
    select p.id, p.user_id, p.state, now() - p.updated_at
      from purchases p
     where p.state in ('requested', 'held', 'provisioning')
       and now() - p.updated_at > older_than
     order by p.updated_at
$$;

-- Fleet capacity, counting only servers something can actually be placed on.
create or replace function fleet_utilisation(max_silence interval)
returns table (used bigint, capacity bigint)
language sql stable as $$
    select coalesce(sum(live.used), 0)::bigint,
           coalesce(sum(s.capacity), 0)::bigint
      from servers s
      left join lateral (
          select count(*) as used
            from instances i
           where i.server_id = s.id and i.desired <> 'removed'
      ) live on true
     where not s.draining
       and s.last_seen is not null
       and now() - s.last_seen <= max_silence
$$;

commit;
