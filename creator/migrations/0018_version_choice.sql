-- 0018: customer-chosen versions (agentmanager/UPGRADE-CHOICE.md).
--
-- The owner of a bot decides which release it runs, up or down; the platform
-- forces only a release marked security. Expand-only: new columns with
-- defaults, one widened check, new tables, new triggers. Nothing is dropped
-- and no row is rewritten except the released_at backfill.
--
-- Invariants this migration makes the database enforce:
--
--   * a released version has a release time (stamped by a trigger);
--   * a product's security floor is one of ITS OWN versions, and releasing a
--     security version moves the floor to it, only forward;
--   * a fleet rollout can only target a security release (R4); a customer
--     rollout is made by a person ("user:<id>");
--   * a customer is told about a new release at most once per (user,
--     version): the row in version_notices is the claim, taken before the
--     message is sent (the pattern of upgrade_notices, 0017).
--
-- Version order is, as in 0017's rollback floor and downgrade guard, the
-- order releases were CREATED: (created_at, id). One definition everywhere.

begin;

alter table product_versions
    add column security    boolean not null default false,
    add column notes       text    not null default '',
    add column released_at timestamptz;

-- Backfill: a version already released was released no later than it was
-- created now; created_at is the best truth we have.
update product_versions set released_at = created_at where released and released_at is null;

alter table product_versions
    add constraint released_has_a_time check (not released or released_at is not null),
    add constraint notes_are_short     check (length(notes) <= 2000),
    add constraint product_versions_id_product_key unique (id, product_id);

-- The oldest release anyone may install because of security. NULL until the
-- first security release. The composite key keeps it inside its own product.
alter table products add column security_floor_version_id text;
alter table products add constraint security_floor_in_own_product
    foreign key (security_floor_version_id, id) references product_versions (id, product_id);

-- Stamp released_at when a version becomes released.
create or replace function stamp_release_time()
returns trigger language plpgsql as $$
begin
    if new.released and new.released_at is null then
        new.released_at := now();
    end if;
    return new;
end $$;

create trigger product_versions_stamp_release_time
    before insert or update of released on product_versions
    for each row execute function stamp_release_time();

-- Releasing a security version raises the product's security floor to it,
-- never lowers it: the floor is the newest security release, by creation
-- order. The operator then starts the fleet rollout (a separate decision).
create or replace function raise_security_floor()
returns trigger language plpgsql as $$
begin
    if new.released and new.security then
        update products p
           set security_floor_version_id = new.id
         where p.id = new.product_id
           and (p.security_floor_version_id is null
                or exists (select 1 from product_versions f
                            where f.id = p.security_floor_version_id
                              and (f.created_at, f.id) < (new.created_at, new.id)));
    end if;
    return new;
end $$;

create trigger product_versions_raise_security_floor
    after insert or update of released, security on product_versions
    for each row execute function raise_security_floor();

-- rollouts: a new kind, and the rules that go with the new policy. 'renewal'
-- stays in the check for rows made before this migration; nothing creates one
-- any more (R3).
alter table rollouts drop constraint rollouts_kind_check;
alter table rollouts add constraint rollouts_kind_check
    check (kind in ('fleet', 'single', 'renewal', 'rollback', 'customer'));
alter table rollouts add constraint customer_rollout_has_a_person
    check (kind <> 'customer' or created_by like 'user:%');

-- R4: the platform moves instances by itself only for a security release.
-- (A trigger, not a check: it reads another table. Old fleet rollouts, made
-- before this migration, are not re-checked.)
create or replace function assert_fleet_is_security()
returns trigger language plpgsql as $$
begin
    if new.kind = 'fleet'
       and not exists (select 1 from product_versions v where v.id = new.to_version_id and v.security) then
        raise exception 'a fleet rollout may only target a security release (version %)', new.to_version_id
            using errcode = 'check_violation', constraint = 'fleet_needs_security_release';
    end if;
    return new;
end $$;

create trigger rollouts_fleet_needs_security
    before insert on rollouts
    for each row execute function assert_fleet_is_security();

-- How many customer changes an instance had lately (R7's 5 per 24 h).
create index rollouts_customer_idx on rollouts (created_at desc) where kind = 'customer';

-- "A new release is out": told once per (user, version), through the same
-- claim-then-send path as every other notice.
create table version_notices (
    user_id     text not null,
    version_id  text not null references product_versions(id),
    claimed_at  timestamptz not null,
    sent_at     timestamptz,
    gave_up_at  timestamptz,
    gave_up_why text,
    primary key (user_id, version_id),
    constraint version_notice_sent_or_gave_up_not_both check (sent_at is null or gave_up_at is null)
);

-- upgrade_notices: what the message says depends on what happened, and the
-- row records which words were sent. 'upgrade' is the pre-0018 text (an
-- operator-driven upgrade); the others are the customer's own change, a
-- forced security update, and a change that did not take.
alter table upgrade_notices
    add column kind text not null default 'upgrade'
        check (kind in ('upgrade', 'customer', 'security', 'not_applied'));

commit;
