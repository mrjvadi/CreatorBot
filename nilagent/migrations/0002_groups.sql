-- 0002_groups.sql: group chats. Expand-only: version 1 keeps working.

create table groups (
    id        bigint primary key,
    title     text not null default '',
    username  text not null default '',
    state     text not null default 'new' check (state in ('new', 'approved', 'blocked')),
    present   boolean not null default true,
    settings  jsonb not null default '{}',
    adapted   jsonb,
    joined_at timestamptz not null,
    last_seen timestamptz not null,
    told      boolean not null default false,
    answers   bigint not null default 0,
    day       date,
    day_count integer not null default 0
);

create table group_usage (
    group_id  bigint not null,
    user_id   bigint not null,
    day       date not null,
    day_count integer not null default 0,
    primary key (group_id, user_id)
);

alter table runs add column chat_id bigint not null default 0;

grant select, insert, update, delete on groups, group_usage to nilagent_app;
