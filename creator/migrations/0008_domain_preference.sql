-- 0008: the owner picks the main address; plans carry a domain limit.
--
-- Until now a custom domain that turned active became the canonical host by
-- itself, and the links the bot hands out changed with it. The owner decides
-- that now (domain.main): a new or newly activated domain never becomes
-- canonical on its own.
--
-- `preferred` is the owner's choice, at most one per instance. Canonical is
-- derived from it: the preferred host while it is active, otherwise the
-- default host. An instance that has never chosen prefers its default host, so
-- "no explicit choice" and "chose the default" are the same row state.
--
-- Additive: a creator that predates this keeps working against the migrated
-- database (it ignores both columns).

begin;

-- ── instance_domains.preferred ─────────────────────────────────────────────
alter table instance_domains
    add column preferred boolean not null default false;

-- No live bot changes address because of this migration: the custom host that
-- is canonical today becomes the preferred one ...
update instance_domains set preferred = true where canonical and kind = 'custom';

-- ... and every instance that has no preferred host prefers its default.
update instance_domains d set preferred = true
 where d.kind = 'default'
   and not exists (select 1 from instance_domains p
                    where p.instance_id = d.instance_id and p.preferred);

-- A removed host is not a choice anyone can still hold.
alter table instance_domains add constraint only_live_hosts_are_preferred
    check (not preferred or state <> 'removed');

-- At most one preferred host per instance.
create unique index instance_domains_one_preferred
    on instance_domains (instance_id) where preferred;

-- ── plans.max_domains ──────────────────────────────────────────────────────
-- How many custom domains an instance on this plan may add. NULL: the
-- platform's DOMAINS_PER_INSTANCE. 0: custom domains are not part of this
-- plan. Lowering it never removes domains an instance already has; it only
-- blocks adding more.
alter table plans
    add column max_domains int check (max_domains is null or max_domains >= 0);

commit;
