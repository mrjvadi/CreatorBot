-- 0004_files_providers.sql: the person's public links, the day's download count
-- and the providers of pictures and voice. Expand-only.

create table files (
    id          bigserial primary key,
    user_id     bigint not null,
    cdn_id      text not null,
    url         text not null,
    name        text not null,
    size        bigint not null,
    type        text not null default '',
    source_host text not null default '',
    created_at  timestamptz not null,
    deleted_at  timestamptz,
    expires_at  timestamptz
);
create index files_user on files (user_id, id) where deleted_at is null;
create index files_expiry on files (expires_at) where deleted_at is null and expires_at is not null;

create table download_days (
    user_id bigint primary key,
    day     date not null,
    count   integer not null
);

create table providers (
    id         bigserial primary key,
    kind       text not null check (kind in ('chat', 'image', 'speech', 'transcribe', 'vision')),
    name       text not null,
    base_url   text not null,
    model      text not null,
    key_sealed bytea,
    enabled    boolean not null default true,
    position   integer not null default 0
);

grant select, insert, update, delete on files, download_days, providers to nilagent_app;
grant usage on sequence files_id_seq, providers_id_seq to nilagent_app;
