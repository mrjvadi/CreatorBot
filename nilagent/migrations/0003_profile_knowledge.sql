-- 0003_profile_knowledge.sql: what Nil learns about a person from their own
-- words, the shared knowledge bank, and the total limit of all groups.
-- Expand-only.

create extension if not exists pg_trgm;

alter table people add column learning boolean not null default true;
alter table people add column learn_told boolean not null default false;
alter table people add column brief_on boolean not null default false;
alter table people add column brief_hour smallint not null default 9;
alter table people add column brief_day date;
alter table people add column brief_at timestamptz;

create table profile_facts (
    id         bigserial primary key,
    user_id    bigint not null,
    kind       text not null,
    value      text not null,
    value_key  text not null,
    source     text not null default 'chat',
    confidence real not null default 1,
    weight     real not null default 1,
    first_seen timestamptz not null,
    last_seen  timestamptz not null,
    unique (user_id, kind, value_key)
);

-- Shared by everyone: no column says who asked.
create table knowledge (
    id           bigserial primary key,
    kind         text not null,
    subject      text not null default '',
    question     text not null,
    question_key text not null,
    answer       text not null,
    lang         text not null,
    verdict      text not null default '',
    correct_text text not null default '',
    sources      jsonb not null default '[]',
    history      jsonb not null default '[]',
    confidence   real not null default 0,
    learned_at   timestamptz not null,
    checked_at   timestamptz not null,
    expires_at   timestamptz not null,
    changed_at   timestamptz,
    hits         bigint not null default 0,
    locked       boolean not null default false
);
create index knowledge_key on knowledge using gin (question_key gin_trgm_ops);
create index knowledge_due on knowledge (expires_at) where not locked;

create table knowledge_usage (
    day       date primary key,
    answered  bigint not null default 0,
    learned   bigint not null default 0,
    refreshed bigint not null default 0,
    calls     bigint not null default 0
);

create table group_total (
    day   date primary key,
    count bigint not null
);

grant select, insert, update, delete on profile_facts, knowledge, knowledge_usage, group_total to nilagent_app;
grant usage on all sequences in schema public to nilagent_app;
