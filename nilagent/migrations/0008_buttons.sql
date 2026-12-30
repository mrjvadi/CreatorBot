-- 0008_buttons.sql: what an operator arranged on the fixed menus of the bot
-- (products/kit/bottext). The agent is one instance, so the column the store
-- writes by has a constant default. Expand-only.

create table bot_text_state (
    instance_id text   not null default 'nilagent',
    version     bigint not null,
    primary key (instance_id)
);

create table bot_texts (
    instance_id text    not null default 'nilagent',
    key         text    not null check (char_length(key) between 1 and 128),
    value       text    check (octet_length(value) <= 16384),
    hidden      boolean not null default false,
    primary key (instance_id, key)
);

create table bot_text_history (
    instance_id text        not null default 'nilagent',
    id          bigint      generated always as identity,
    key         text        not null check (char_length(key) between 1 and 128),
    value       text        check (octet_length(value) <= 16384),
    hidden      boolean     not null,
    actor       bigint      not null,
    at          timestamptz not null default now(),
    primary key (instance_id, key, id)
);

create table bot_text_failures (
    instance_id text        not null default 'nilagent',
    key         text        not null check (char_length(key) between 1 and 128),
    reason      text        not null check (char_length(reason) <= 64),
    at          timestamptz not null default now(),
    primary key (instance_id, key)
);

grant select, insert, update on bot_text_state to nilagent_app;
grant select, insert, update, delete on bot_texts to nilagent_app;
grant select, insert, delete on bot_text_history to nilagent_app;
grant select, insert, update, delete on bot_text_failures to nilagent_app;
grant usage on all sequences in schema public to nilagent_app;
