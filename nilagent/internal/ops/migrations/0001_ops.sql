-- 0001_ops.sql: nilopsd's own database. nilagentd has no login here.
-- Expand-only, wrapped in a transaction by the runner.

do $$
begin
    if not exists (select 1 from pg_roles where rolname = 'nilops_app') then
        create role nilops_app nologin;
    end if;
end $$;

-- A change waiting for the owner's button. Only the hash of the token is kept.
create table confirmations (
    token_hash bytea primary key,
    owner      bigint not null,
    action     text not null,
    args       text not null,
    target     text not null,
    expires_at timestamptz not null,
    used_at    timestamptz
);

-- What was asked and done. The service can only add to it.
create table log (
    id      bigserial primary key,
    at      timestamptz not null,
    owner   bigint not null,
    kind    text not null,
    action  text not null,
    args    text not null,
    outcome text not null default ''
);
create index log_kind on log (kind, owner, at);

grant select, insert, update, delete on confirmations to nilops_app;
grant select, insert on log to nilops_app;
grant usage on sequence log_id_seq to nilops_app;
