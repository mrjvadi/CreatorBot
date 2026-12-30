-- 0006_learned.sql: what the model was asked once and is answered from memory
-- afterwards. Shared by everybody, so nothing in it belongs to a person: the
-- words of personal, unsafe and live messages are kept only as hashes.
-- Expand-only.

create extension if not exists pg_trgm;

create table learned (
    id         bigserial primary key,
    class      text not null check (class in ('talk', 'fact', 'live', 'personal', 'unsafe')),
    intent     text not null default '',
    style      text not null default '',
    data       jsonb not null default '{}',
    expires_at timestamptz,
    uses       bigint not null default 0,
    last_used  timestamptz not null,
    created_at timestamptz not null
);
create index learned_intent on learned (class, intent, style);

create table learned_phrases (
    phrase     text not null,
    style      text not null default '',
    learned_id bigint not null references learned (id) on delete cascade,
    last_used  timestamptz not null,
    primary key (phrase, style)
);
create index learned_phrases_entry on learned_phrases (learned_id);
create index learned_phrases_like on learned_phrases using gin (phrase gin_trgm_ops);

create table learned_days (
    day      text primary key,
    answered bigint not null default 0,
    calls    bigint not null default 0,
    probes   bigint not null default 0
);

grant select, insert, update, delete on learned, learned_phrases, learned_days to nilagent_app;
grant usage on sequence learned_id_seq to nilagent_app;
