-- creator core: row level security and a least-privilege runtime role
-- (LAW-SECCLOSE-04).
--
-- The runtime login is a member of creator_app and nothing else: not a superuser,
-- no BYPASSRLS, and owner of no table. Every table in this schema gets FORCE
-- ROW LEVEL SECURITY with one policy naming only creator_app, so any other role --
-- another service's runtime, a stray login, the table owner itself -- sees
-- and writes zero rows. The service refuses to start on a privileged DSN.
--
-- Migrations keep running as the separate owner role; that role is never
-- given to a running service. A future table must enable and force RLS and
-- add the creator_app policy in the same migration that creates it.

do $$
begin
    if not exists (select 1 from pg_roles where rolname = 'creator_app') then
        create role creator_app nologin nosuperuser nobypassrls;
    end if;
end
$$;

alter role creator_app nologin nosuperuser nobypassrls;

do $$
declare
    t record;
begin
    for t in
        select tablename from pg_tables where schemaname = 'public'
    loop
        execute format('alter table %I enable row level security', t.tablename);
        execute format('alter table %I force row level security', t.tablename);
        execute format('drop policy if exists creator_app_only on %I', t.tablename);
        execute format(
            'create policy creator_app_only on %I for all to creator_app using (true) with check (true)',
            t.tablename);
        execute format('revoke all on table %I from public', t.tablename);
        execute format(
            'grant select, insert, update, delete on table %I to creator_app', t.tablename);
    end loop;
end
$$;

grant usage, select on all sequences in schema public to creator_app;
revoke all on all sequences in schema public from public;
