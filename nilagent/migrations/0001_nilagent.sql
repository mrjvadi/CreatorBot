-- 0001_nilagent.sql: the agent's schema. Wrapped in a transaction by the
-- runner, expand-only. One database, one agent: there are no tenants; what
-- belongs to a person carries user_id and every query names it.

do $$
begin
    if not exists (select 1 from pg_roles where rolname = 'nilagent_app') then
        create role nilagent_app nologin;
    end if;
end $$;

create table settings (
    id         boolean primary key default true check (id),
    version    bigint not null,
    doc        jsonb not null,
    updated_at timestamptz not null
);

create table people (
    user_id       bigint primary key,
    name          text not null default '',
    username      text not null default '',
    allowed       boolean not null default false,
    blocked       boolean not null default false,
    first_seen    timestamptz,
    last_seen     timestamptz,
    answers       bigint not null default 0,
    day           date,
    day_count     integer not null default 0,
    stranger_told date,
    lang          text not null default '',
    answer_length text not null default ''
);

create table turns (
    id         bigserial primary key,
    chat_id    bigint not null,
    user_id    bigint not null,
    role       text not null check (role in ('user', 'assistant')),
    content    text not null,
    sources    text[] not null default '{}',
    created_at timestamptz not null
);
create index turns_talk on turns (chat_id, user_id, id);
create index turns_age on turns (created_at);

create table summaries (
    chat_id    bigint not null,
    user_id    bigint not null,
    content    text not null,
    upto_id    bigint not null,
    updated_at timestamptz not null,
    primary key (chat_id, user_id)
);

create table memories (
    id         bigserial primary key,
    user_id    bigint not null,
    content    text not null,
    created_at timestamptz not null
);
create index memories_user on memories (user_id, id);

create table reminders (
    id         bigserial primary key,
    user_id    bigint not null,
    chat_id    bigint not null,
    content    text not null,
    due_at     timestamptz not null,
    created_at timestamptz not null,
    sent_at    timestamptz
);
create index reminders_due on reminders (due_at) where sent_at is null;
create index reminders_user on reminders (user_id, id);

-- What happened, never what was said.
create table runs (
    id          bigserial primary key,
    user_id     bigint not null,
    started_at  timestamptz not null,
    ms          bigint not null,
    steps       integer not null,
    tools       text[] not null default '{}',
    tokens      bigint not null,
    outcome     text not null check (outcome in ('ok', 'failed', 'stopped', 'limited')),
    error_class text not null default ''
);
create index runs_recent on runs (started_at desc);

create table seen_updates (
    update_id bigint primary key,
    at        timestamptz not null
);

grant usage on schema public to nilagent_app;
grant select, insert, update, delete on all tables in schema public to nilagent_app;
grant usage on all sequences in schema public to nilagent_app;
