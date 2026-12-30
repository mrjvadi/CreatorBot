-- 0032: bug-fix releases are installed automatically (UPGRADE-CHOICE.md R10-R16).
--
-- A release is a feature (the owner's choice), a fix (installed by creator on
-- every older bot of its X.Y line) or security (forced, as before). Security
-- wins over fix. Every existing release is a feature.
--
-- Expand-only: new columns with defaults, widened checks, a new index, a new
-- table and new triggers. An older creator writes none of the new columns.

begin;

alter table product_versions add column fix boolean not null default false;
-- A fix names its line, so its label is exactly X.Y.Z.
alter table product_versions add constraint fix_label_is_semver
    check (not fix or version ~ '^[0-9]+\.[0-9]+\.[0-9]+$');

-- The kind of a release is fixed once it has been released: bots may already
-- have moved because of it.
create or replace function assert_fix_kind_before_release()
returns trigger language plpgsql as $$
begin
    if new.fix is distinct from old.fix and old.released_at is not null then
        raise exception 'the kind of version % cannot change after its release', old.id
            using errcode = 'check_violation', constraint = 'fix_kind_locked';
    end if;
    return new;
end $$;

create trigger product_versions_fix_kind_locked
    before update of fix on product_versions
    for each row execute function assert_fix_kind_before_release();

-- The operator's switch, per product.
alter table products add column auto_fixes boolean not null default true;

alter table rollouts drop constraint rollouts_kind_check;
alter table rollouts add constraint rollouts_kind_check
    check (kind in ('fleet', 'single', 'renewal', 'rollback', 'customer', 'fix'));

-- At most one open automatic rollout of a product. Together with the fleet
-- index of 0017 and the product row lock both starters take, a product has one
-- open rollout of the two kinds.
create unique index rollouts_one_open_auto_per_product on rollouts (product_id)
    where kind in ('fleet', 'fix') and state in ('running', 'paused');

-- 0: the operator's own bots, updated first. 1: everybody else.
alter table rollout_items add column stage smallint not null default 1;

alter table upgrade_notices drop constraint upgrade_notices_kind_check;
alter table upgrade_notices add constraint upgrade_notices_kind_check
    check (kind in ('upgrade', 'customer', 'security', 'not_applied', 'fix'));

alter table version_admin_log drop constraint version_admin_log_action_check;
alter table version_admin_log add constraint version_admin_log_action_check
    check (action in ('state', 'label', 'delete', 'plan_version', 'kind', 'auto_fixes', 'fix_superseded'));

-- The operator is told once about each bot a fix failed on.
create table fix_alerts (
    item_id     text primary key references rollout_items(id),
    claimed_at  timestamptz not null,
    sent_at     timestamptz,
    gave_up_at  timestamptz,
    gave_up_why text,
    constraint fix_alert_sent_or_gave_up_not_both check (sent_at is null or gave_up_at is null)
);

-- A fix rollout that a security rollout ended: what it returns to when the
-- catch-up reopens it, so a paused fix (or one whose last bot failed) does not
-- start by itself. Null for every other rollout.
alter table rollouts add column held text check (held in ('running', 'operator', 'failure'));

-- ── the order of releases ──────────────────────────────────────────────────
--
-- The one definition of "newer", used by every query and, through
-- release_key, by versionpolicy. A label X.Y.Z (or X.Y.Z-pre, before X.Y.Z)
-- is ordered by its numbers, because a fix 0.3.2 is built after 0.4.0 and is
-- still older. Any other label has no numbers: it sorts right after the
-- highest numbered release that existed when it was built, so it keeps its
-- place in time without breaking the order into a cycle. Ties: build time,
-- then id.

create or replace function semver_key(label text) returns bigint[]
language sql immutable as $$
    select case when m is null then null
                else array[m[1]::bigint, m[2]::bigint, m[3]::bigint, case when m[4] is null then 1 else 0 end] end
      from (select regexp_match(label, '^([0-9]{1,9})\.([0-9]{1,9})\.([0-9]{1,9})(-[0-9A-Za-z.-]+)?$') as m) x
$$;

create or replace function release_key(vid text) returns bigint[]
language sql stable as $$
    select coalesce(
               semver_key(v.version),
               (select k[1:3] || 2::bigint
                  from (select semver_key(p.version) as k
                          from product_versions p
                         where p.product_id = v.product_id and (p.created_at, p.id) < (v.created_at, v.id)) e
                 where k is not null
                 order by k desc limit 1),
               array[-1, -1, -1, 2]::bigint[])
           || (extract(epoch from v.created_at) * 1000000)::bigint
      from product_versions v where v.id = vid
$$;

create or replace function release_before(a text, b text) returns boolean
language sql stable as $$
    select (release_key(a), a) < (release_key(b), b)
$$;

-- The schema rollback floor. A migration of some release said: code older
-- than F cannot read the database. "Older" must be safe both ways: a lower
-- number (a 0.3.x line never learned 0.4's schema, however late it was built)
-- or built before F (whatever its number, it was written without F's schema).
-- So a release is allowed only when it is at or after F in both orders.
-- server '' or null asks about every server.
create or replace function schema_blocked(target text, server text) returns boolean
language sql stable as $$
    select exists (
        select 1
          from product_versions t
          join product_versions v on v.product_id = t.product_id and v.rollback_floor_version_id is not null
          join product_versions f on f.id = v.rollback_floor_version_id
          join version_migrations m on m.version_id = v.id and m.state = 'succeeded'
         where t.id = target
           and (coalesce(server, '') = '' or m.server_id = server)
           and (release_before(t.id, f.id) or (t.created_at, t.id) < (f.created_at, f.id)))
$$;

-- 0018's security floor moved by build time; it moves by release order now.
create or replace function raise_security_floor()
returns trigger language plpgsql as $$
begin
    if new.released and new.security then
        update products p
           set security_floor_version_id = new.id
         where p.id = new.product_id
           and (p.security_floor_version_id is null
                or release_before(p.security_floor_version_id, new.id));
    end if;
    return new;
end $$;

commit;
