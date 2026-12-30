-- 0030: three visible states for a release (dev, released, withdrawn).
--
-- Expand-only: new columns with defaults, one new table pair, new checks and
-- triggers. `released` keeps its meaning and every query that reads it keeps
-- working: released <=> the state is "released". The other two states are
-- both "not released":
--
--   dev        not released, never withdrawn. Hidden from customers; only a
--              platform admin sees it, on a bot of their own.
--   released   customers see it and may choose it (versionpolicy decides).
--   withdrawn  broken. Nobody can choose it, no purchase installs it. Bots
--              already on it keep running; their owners are told once.
--
-- The order of releases is still (created_at, id); a label ("1.2.0") is only
-- a name and may be renamed.

begin;

alter table product_versions
    add column withdrawn_at     timestamptz,
    add column withdrawn_reason text not null default '',
    add column withdrawn_by     text not null default '',
    add column state_changed_at timestamptz,
    add column state_changed_by text not null default '';

alter table product_versions
    add constraint released_and_withdrawn_never_together
        check (not (released and withdrawn_at is not null)),
    add constraint withdrawn_reason_is_short
        check (length(withdrawn_reason) <= 200),
    add constraint withdrawn_says_why
        check (withdrawn_at is null or length(btrim(withdrawn_reason)) > 0);

-- The release that is a product's security floor cannot stop being released:
-- every other release below it is already refused, so hiding it would leave
-- the product with a floor nobody can install. The operator ships a newer
-- security release first (that moves the floor), then hides this one.
create or replace function assert_security_floor_stays_released()
returns trigger language plpgsql as $$
begin
    if old.released and not new.released
       and exists (select 1 from products p where p.security_floor_version_id = old.id) then
        raise exception 'version % is the security floor of its product; publish a newer security release first', old.id
            using errcode = 'check_violation', constraint = 'security_floor_stays_released';
    end if;
    return new;
end $$;

create trigger product_versions_floor_stays_released
    before update of released on product_versions
    for each row execute function assert_security_floor_stays_released();

-- One row per operator command on a release or on which release a plan sells.
-- It is the audit trail and the idempotency record: a repeated key answers
-- what the first one did. No foreign keys: the trail must outlive a deleted
-- release.
create table version_admin_log (
    key        text primary key check (key <> ''),
    at         timestamptz not null default now(),
    actor      text not null check (actor <> ''),
    action     text not null check (action in ('state', 'label', 'delete', 'plan_version')),
    subject    text not null,
    detail     text not null default '',
    outcome    text not null default ''
);

create index version_admin_log_subject_idx on version_admin_log (subject, at desc);

-- "This release was withdrawn; move to another": told once per (owner,
-- release), by the claim-then-send path of version_notices (0018).
create table withdrawn_notices (
    user_id     text not null,
    version_id  text not null,
    claimed_at  timestamptz not null,
    sent_at     timestamptz,
    gave_up_at  timestamptz,
    gave_up_why text,
    primary key (user_id, version_id),
    constraint withdrawn_notice_sent_or_gave_up_not_both check (sent_at is null or gave_up_at is null)
);

commit;
