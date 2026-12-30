-- 0017: version upgrades of running instances (agentmanager/UPGRADE.md §5).
--
-- Until now an instance kept the image it was provisioned with, and a renewal
-- only CLAIMED it had moved (store.Renew wrote instances.version_id with no
-- redeploy). From here on:
--
--   subscriptions.version_id  the release the customer is ENTITLED to (a
--                             renewal moves it)
--   instances.version_id      the release that RUNS; only a successful upgrade
--                             (rollout_items -> done) moves it
--
-- The tables:
--
--   rollouts          one operator action (fleet / single / rollback) or one
--                     renewal. A product has at most one open fleet rollout.
--   rollout_items     one instance in a rollout. 'upgrading' is claimed in the
--                     database BEFORE the agent command is sent, and the
--                     command's key ('up:<item id>') is stored, so a creatord
--                     that dies between claim and send re-sends the same key.
--                     An instance has at most one 'upgrading' item.
--   version_migrations  one shared-database migration job per (release,
--                     server): 'pending' -> 'running' (claimed, then sent)
--                     -> 'succeeded' | 'failed'. A release of a product whose
--                     schema can change (products.migrates) cannot be sold
--                     (released, or linked to a plan) until it has succeeded
--                     on every server that hosts the product.
--   upgrade_notices   the customer is told once that the bot was updated: the
--                     row is the claim, taken before the message is sent.
--
-- Differences from the ADR's SQL, all additive: rollout_items.last_sent_at
-- (when the agent command was last sent, for the re-send timer),
-- version_migrations.attempt/last_sent_at (a failed job is retried under a new
-- key), a finished_at/state pairing on version_migrations, and the two release
-- gates below.

begin;

alter table products         add column migrates boolean not null default false;
alter table product_versions add column rollback_floor_version_id text references product_versions(id);

-- The agent's latest word about this instance's upgrade, copied from each
-- heartbeat (level, not edge: a missed heartbeat loses nothing).
alter table instances
    add column prev_version_id     text references product_versions(id),
    add column upgraded_at         timestamptz,
    add column upgrade_key         text,
    add column upgrade_phase       text,
    add column upgrade_outcome     text,
    add column upgrade_reason      text,
    add column upgrade_reported_at timestamptz;

create table rollouts (
    id              text primary key,
    key             text not null unique,
    kind            text not null check (kind in ('fleet', 'single', 'renewal', 'rollback')),
    product_id      text not null references products(id),
    from_version_id text references product_versions(id),
    to_version_id   text not null references product_versions(id),
    batch_size      int  not null default 1 check (batch_size between 1 and 50),
    include_grace   boolean not null default false,
    allow_downgrade boolean not null default false,
    state           text not null default 'running'
                    check (state in ('running', 'paused', 'completed', 'aborted', 'stopped')),
    paused_by       text check (paused_by in ('operator', 'failure')),
    pause_note      text,
    created_by      text not null check (created_by <> ''),
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now(),
    finished_at     timestamptz,
    constraint paused_says_why     check ((state = 'paused') = (paused_by is not null)),
    constraint finished_has_a_time check ((state in ('completed', 'aborted', 'stopped')) = (finished_at is not null)),
    constraint a_move_is_a_move    check (from_version_id is distinct from to_version_id)
);

create index rollouts_product_idx on rollouts (product_id, created_at desc);

-- One open fleet rollout per product. single / renewal / rollback are free:
-- what bounds them is one 'upgrading' item per instance (below).
create unique index rollouts_one_open_fleet_per_product on rollouts (product_id)
    where kind = 'fleet' and state in ('running', 'paused');

create table rollout_items (
    id              text primary key,
    rollout_id      text not null references rollouts(id),
    instance_id     text not null references instances(id),
    server_id       text references servers(id),
    from_version_id text not null references product_versions(id),
    to_version_id   text not null references product_versions(id),
    state           text not null default 'pending'
                    check (state in ('pending', 'upgrading', 'done', 'rolled_back', 'failed', 'skipped')),
    reason          text,
    attempt         int  not null default 0,
    agent_key       text,
    phase           text,
    started_at      timestamptz,
    last_sent_at    timestamptz,
    finished_at     timestamptz,
    updated_at      timestamptz not null default now(),
    unique (rollout_id, instance_id),
    constraint upgrading_has_a_key check (state <> 'upgrading' or (agent_key is not null and started_at is not null)),
    constraint final_has_a_time    check ((state in ('done', 'rolled_back', 'failed', 'skipped')) = (finished_at is not null))
);

-- Two upgrades of one instance at once are impossible, whoever starts them.
create unique index rollout_items_one_inflight_per_instance on rollout_items (instance_id) where state = 'upgrading';
create index rollout_items_pending_idx on rollout_items (rollout_id, id) where state = 'pending';
create index rollout_items_instance_idx on rollout_items (instance_id, updated_at desc);

create table version_migrations (
    version_id   text not null references product_versions(id),
    server_id    text not null references servers(id),
    key          text not null unique,
    attempt      int  not null default 1 check (attempt >= 1),
    state        text not null check (state in ('pending', 'running', 'succeeded', 'failed')),
    reason       text,
    requested_at timestamptz not null default now(),
    last_sent_at timestamptz,
    finished_at  timestamptz,
    primary key (version_id, server_id),
    constraint finished_migration_has_a_time check ((state in ('succeeded', 'failed')) = (finished_at is not null)),
    constraint failed_migration_says_why     check (state <> 'failed' or reason is not null)
);

create table upgrade_notices (
    item_id     text primary key references rollout_items(id),
    claimed_at  timestamptz not null,
    sent_at     timestamptz,
    gave_up_at  timestamptz,
    gave_up_why text,
    constraint sent_or_gave_up_not_both check (sent_at is null or gave_up_at is null)
);

-- ── the release gate ──────────────────────────────────────────────────────
--
-- A release that changes the shared schema must have migrated every server
-- that hosts the product before a NEW purchase can land on it: a fresh buyer
-- is provisioned with the plan's current release, and an unprepared database
-- is a certain failure after the money is held. Two doors lead there, and both
-- are closed: marking the release 'released' and pointing a plan at it. A
-- server counts as prepared for a release if its migration succeeded there, or
-- if an instance already runs that release there.
-- Products with migrates = false are never affected.

create or replace function version_is_prepared(vid text)
returns boolean language sql stable as $$
    select not exists (
        select 1
          from product_versions v
          join products p on p.id = v.product_id
         where v.id = vid and p.migrates
           and exists (
               select 1 from instances i
                where i.product_id = v.product_id and i.desired <> 'removed' and i.server_id is not null
                  and not exists (
                      select 1 from version_migrations m
                       where m.version_id = v.id and m.server_id = i.server_id and m.state = 'succeeded')
                  -- an instance already running this very release on that
                  -- server proves the schema suits it (the release in service
                  -- before migrates was switched on has no job to show)
                  and not exists (
                      select 1 from instances r
                       where r.version_id = v.id and r.server_id = i.server_id and r.desired <> 'removed'))
    )
$$;

create or replace function assert_release_is_prepared()
returns trigger language plpgsql as $$
begin
    if new.released and (tg_op = 'INSERT' or not old.released) and not version_is_prepared(new.id) then
        raise exception 'version % has a schema migration that has not succeeded on every server hosting the product; prepare it first', new.id
            using errcode = 'check_violation', constraint = 'migration_not_prepared';
    end if;
    return new;
end $$;

create trigger product_versions_release_needs_migration
    before insert or update of released on product_versions
    for each row execute function assert_release_is_prepared();

create or replace function assert_plan_version_is_prepared()
returns trigger language plpgsql as $$
begin
    if (tg_op = 'INSERT' or new.version_id is distinct from old.version_id) and not version_is_prepared(new.version_id) then
        raise exception 'plan % points at version % whose schema migration has not succeeded on every server hosting the product; prepare it first', new.id, new.version_id
            using errcode = 'check_violation', constraint = 'migration_not_prepared';
    end if;
    return new;
end $$;

create trigger plans_version_needs_migration
    before insert or update of version_id on plans
    for each row execute function assert_plan_version_is_prepared();

commit;
