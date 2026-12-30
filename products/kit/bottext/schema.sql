-- What an owner changed in the bot's texts and buttons. Paste this into the
-- product's migration (the runner wraps the file in a transaction) after
-- replacing the two placeholders:
--   CURRENT_INSTANCE  the product's function returning the connection's instance
--   APP_ROLE          the product's application role
-- It only adds tables. bottext.AssertSchema proves a migrated database matches.

-- One row per instance: every save raises version, and a save that read an
-- older one is refused.
create table bot_text_state (
    instance_id text   not null default CURRENT_INSTANCE(),
    version     bigint not null,
    primary key (instance_id)
);

create table bot_texts (
    instance_id text    not null default CURRENT_INSTANCE(),
    key         text    not null check (char_length(key) between 1 and 128),
    value       text    check (octet_length(value) <= 16384),
    hidden      boolean not null default false,
    primary key (instance_id, key)
);

create table bot_text_history (
    instance_id text        not null default CURRENT_INSTANCE(),
    id          bigint      generated always as identity,
    key         text        not null check (char_length(key) between 1 and 128),
    value       text        check (octet_length(value) <= 16384),
    hidden      boolean     not null,
    actor       bigint      not null,
    at          timestamptz not null default now(),
    primary key (instance_id, key, id)
);

create table bot_text_failures (
    instance_id text        not null default CURRENT_INSTANCE(),
    key         text        not null check (char_length(key) between 1 and 128),
    reason      text        not null check (char_length(reason) <= 64),
    at          timestamptz not null default now(),
    primary key (instance_id, key)
);

alter table bot_text_state enable row level security;
alter table bot_text_state force row level security;
create policy bot_text_state_tenant on bot_text_state
    using (instance_id = CURRENT_INSTANCE())
    with check (instance_id = CURRENT_INSTANCE());
grant select, insert, update on bot_text_state to APP_ROLE;

alter table bot_texts enable row level security;
alter table bot_texts force row level security;
create policy bot_texts_tenant on bot_texts
    using (instance_id = CURRENT_INSTANCE())
    with check (instance_id = CURRENT_INSTANCE());
grant select, insert, update, delete on bot_texts to APP_ROLE;

alter table bot_text_history enable row level security;
alter table bot_text_history force row level security;
create policy bot_text_history_tenant on bot_text_history
    using (instance_id = CURRENT_INSTANCE())
    with check (instance_id = CURRENT_INSTANCE());
grant select, insert, delete on bot_text_history to APP_ROLE;

alter table bot_text_failures enable row level security;
alter table bot_text_failures force row level security;
create policy bot_text_failures_tenant on bot_text_failures
    using (instance_id = CURRENT_INSTANCE())
    with check (instance_id = CURRENT_INSTANCE());
grant select, insert, update, delete on bot_text_failures to APP_ROLE;
