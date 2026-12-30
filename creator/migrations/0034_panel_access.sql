-- 0034: panel admins, the panel's audit log and internal notes on users.
--
-- The owners stay in the panel's PLATFORM_ADMINS; this table only holds the
-- admins added from the page. A removed admin keeps their row. The audit log
-- and the notes are append-only, enforced here: nothing can change or delete
-- a row. Additive.

begin;

create table panel_admins (
    user_id     text        primary key check (user_id ~ '^user:[1-9][0-9]{0,15}$'),
    permissions text[]      not null default '{}',
    added_by    text        not null,
    added_at    timestamptz not null default now(),
    updated_at  timestamptz not null default now(),
    removed_at  timestamptz
);

create table panel_audit (
    id     bigserial   primary key,
    at     timestamptz not null default now(),
    actor  text        not null check (actor <> ''),
    action text        not null check (action <> ''),
    target text        not null default '',
    before jsonb,
    after  jsonb
);

create index panel_audit_actor on panel_audit (actor, id);
create index panel_audit_action on panel_audit (action, id);
create index panel_audit_at on panel_audit (at);

create table user_notes (
    id      bigserial   primary key,
    user_id text        not null,
    author  text        not null,
    note    text        not null check (note <> ''),
    at      timestamptz not null default now()
);

create index user_notes_user on user_notes (user_id, id);

create function refuse_change() returns trigger language plpgsql as $$
begin
    raise exception '% is append-only', tg_table_name using errcode = 'check_violation';
end $$;

create trigger panel_audit_append_only
    before update or delete or truncate on panel_audit
    for each statement execute function refuse_change();

create trigger user_notes_append_only
    before update or delete or truncate on user_notes
    for each statement execute function refuse_change();

commit;
