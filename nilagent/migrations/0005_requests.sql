-- 0005_requests.sql: standing requests of a person (chat_id 0) or of a group
-- (user_id 0) about how the agent talks to them. Expand-only.

create table requests (
    id         bigserial primary key,
    chat_id    bigint not null default 0,
    user_id    bigint not null default 0,
    kind       text not null check (kind in ('call_me', 'reply', 'react', 'style', 'habit')),
    key        text not null default '',
    trigger    text not null default '',
    action     text not null default '',
    fields     jsonb not null default '{}',
    created_by bigint not null default 0,
    created_at timestamptz not null,
    check ((chat_id = 0) <> (user_id = 0)),
    unique (chat_id, user_id, kind, key)
);

grant select, insert, update, delete on requests to nilagent_app;
grant usage on sequence requests_id_seq to nilagent_app;
