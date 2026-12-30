-- 0001_monitor.sql: the monitor's schema. Every file is wrapped in a
-- transaction by the runner and is expand-only. One database, one operator:
-- there are no tenants here.

do $$
begin
    if not exists (select 1 from pg_roles where rolname = 'monitor_app') then
        create role monitor_app nologin;
    end if;
end $$;

create table servers (
    server        text primary key,
    last_beat     timestamptz not null,
    mem_total_mb  bigint not null default 0,
    mem_avail_mb  bigint not null default 0,
    disk_total_mb bigint not null default 0,
    disk_free_mb  bigint not null default 0
);

-- A central service (svc:, seen as a container; http:, seen by its health
-- address) or a customer's instance (bot:).
create table components (
    id         text primary key,
    kind       text not null,
    name       text not null,
    server     text not null default '',
    product    text not null default '',
    version    text not null default '',
    state      text not null,
    reason     text not null default '',
    since      timestamptz not null,
    seen_at    timestamptz not null,
    restarts   integer not null default 0,
    started_at timestamptz
);

-- History is changes of state, not heartbeats, and is never pruned.
create table status_changes (
    id        bigserial primary key,
    component text not null,
    old_state text not null,
    new_state text not null,
    reason    text not null default '',
    at        timestamptz not null
);
create index status_changes_component on status_changes (component, at desc);

create table restarts (
    component text not null,
    at        timestamptz not null,
    n         integer not null
);
create index restarts_at on restarts (at);

create table marks (
    server    text not null,
    container text not null,
    mark      timestamptz not null,
    primary key (server, container)
);

create table error_groups (
    id          bigserial primary key,
    fingerprint text not null unique,
    source      text not null,
    kind        text not null,
    message     text not null,
    error       text not null default '',
    code        text not null default '',
    count       bigint not null,
    first_at    timestamptz not null,
    last_at     timestamptz not null,
    opened_at   timestamptz not null,
    resolved_at timestamptz,
    resolved_by text not null default '',
    reopened    integer not null default 0,
    versions    text[] not null default '{}'
);
create index error_groups_last on error_groups (last_at desc);

create table error_sources (
    group_id  bigint not null references error_groups (id),
    component text not null,
    count     bigint not null,
    primary key (group_id, component)
);
create index error_sources_component on error_sources (component);

-- A few examples per group; the oldest make room.
create table error_samples (
    id        bigserial primary key,
    group_id  bigint not null references error_groups (id),
    at        timestamptz not null,
    component text not null,
    version   text not null default '',
    error     text not null default '',
    stack     text not null default ''
);
create index error_samples_group on error_samples (group_id, id desc);

-- Counts per minute, only for seeing a spike; pruned after a few hours.
create table error_buckets (
    group_id bigint not null references error_groups (id),
    minute   timestamptz not null,
    n        bigint not null,
    primary key (group_id, minute)
);

create table alerts (
    id          bigserial primary key,
    key         text not null,
    kind        text not null,
    severity    text not null,
    args        jsonb not null,
    opened_at   timestamptz not null,
    updated_at  timestamptz not null,
    resolved_at timestamptz,
    acked_by    text not null default ''
);
create unique index alerts_open on alerts (key) where resolved_at is null;
create index alerts_recent on alerts (updated_at desc);

create table alert_messages (
    alert_id   bigint not null references alerts (id),
    chat_id    bigint not null,
    message_id bigint not null,
    shown      text not null,
    primary key (alert_id, chat_id)
);

create table mutes (
    key   text primary key,
    until timestamptz not null
);

create table people (
    telegram_id bigint not null,
    role        text not null check (role in ('chat', 'allowed')),
    primary key (telegram_id, role)
);

create table switches (
    key     text primary key,
    enabled boolean not null
);

create table notes (
    key   text primary key,
    value text not null
);

grant usage on schema public to monitor_app;
grant select, insert, update, delete on all tables in schema public to monitor_app;
grant usage on all sequences in schema public to monitor_app;
