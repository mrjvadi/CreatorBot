-- ads core: row level security and a least-privilege runtime role
-- (LAW-SECCLOSE-04).
--
-- The runtime login is a member of ads_app and nothing else: not a superuser,
-- no BYPASSRLS, and owner of no table. Every table in this schema gets FORCE
-- ROW LEVEL SECURITY with one policy naming only ads_app, so any other role --
-- another service's runtime, a stray login, the table owner itself -- sees
-- and writes zero rows. The service refuses to start on a privileged DSN.
--
-- Migrations keep running as the separate owner role; that role is never
-- given to a running service. A future table must enable and force RLS and
-- add the ads_app policy in the same migration that creates it.

do $$
begin
    if not exists (select 1 from pg_roles where rolname = 'ads_app') then
        create role ads_app nologin nosuperuser nobypassrls;
    end if;
end
$$;

alter role ads_app nologin nosuperuser nobypassrls;

do $$
declare
    t record;
begin
    for t in
        select tablename from pg_tables where schemaname = 'public'
    loop
        execute format('alter table %I enable row level security', t.tablename);
        execute format('alter table %I force row level security', t.tablename);
        execute format('drop policy if exists ads_app_only on %I', t.tablename);
        execute format(
            'create policy ads_app_only on %I for all to ads_app using (true) with check (true)',
            t.tablename);
        execute format('revoke all on table %I from public', t.tablename);
        execute format(
            'grant select, insert, update, delete on table %I to ads_app', t.tablename);
    end loop;
end
$$;

grant usage, select on all sequences in schema public to ads_app;
revoke all on all sequences in schema public from public;
