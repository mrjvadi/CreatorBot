-- The pairing table every product keeps in its own database. Paste it into
-- the product's migration (the runner wraps the file in a transaction, so no
-- begin/commit) after replacing the two placeholders:
--   CURRENT_INSTANCE  the product's function returning the connection's
--                     instance, e.g. member_current_instance
--   APP_ROLE          the product's application role, e.g. member_app
-- Isolation is the database's job: the policy below lets a connection see
-- only the rows of the instance it identified as, and FORCE applies it to the
-- table owner too. link.AssertSchema proves a migrated database matches.
-- A key is AES-256-GCM sealed (secretbox); next_key_* is a key waiting for
-- the peer to confirm it, valid next to the current one until then.

create table bot_links (
    instance_id     text        not null default CURRENT_INSTANCE(),
    address         text        not null check (address ~ '^[a-z2-7]{26}$'),
    product         text        not null check (product ~ '^[a-z0-9_-]{1,32}$'),
    role            text        not null check (role in ('provider', 'consumer')),
    username        text        not null default '' check (username ~ '^[A-Za-z0-9_]{0,32}$'),
    label           text        not null default '' check (char_length(label) <= 64),
    key_id          integer     not null check (key_id between 0 and 65535),
    key_sealed      bytea       not null,
    next_key_id     integer     check (next_key_id between 0 and 65535),
    next_key_sealed bytea,
    connected_at    timestamptz,
    last_seen_at    timestamptz,
    last_error      text        not null default '' check (char_length(last_error) <= 64),
    created_at      timestamptz not null default now(),
    rotated_at      timestamptz,
    primary key (instance_id, address),
    check ((next_key_id is null) = (next_key_sealed is null))
);

alter table bot_links enable row level security;
alter table bot_links force row level security;
create policy bot_links_tenant on bot_links
    using (instance_id = CURRENT_INSTANCE())
    with check (instance_id = CURRENT_INSTANCE());
grant select, insert, update, delete on bot_links to APP_ROLE;
