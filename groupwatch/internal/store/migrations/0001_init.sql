-- groupwatch schema. Expand-only from here on: add tables and nullable
-- columns, never drop or rename. No table holds message text.

create table chats (
    chat_id    bigint primary key,
    title      text        not null default '',
    username   text        not null default '',
    owner      bigint      not null default 0,
    members    int         not null default 0,
    can_post   boolean     not null default false,
    can_delete boolean     not null default false,
    active     boolean     not null default true,
    added_at   timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

-- One row per flush of the in-memory accumulator: counts only.
create table segments (
    id         bigserial primary key,
    chat_id    bigint      not null,
    day        date        not null,
    summary    jsonb       not null,
    created_at timestamptz not null default now()
);
create index segments_chat_day on segments (chat_id, day);

-- Who spoke how often; ids and counts, no content. Feeds senders_7d,
-- the gini and cross_group.
create table day_senders (
    chat_id bigint not null,
    day     date   not null,
    user_id bigint not null,
    msgs    int    not null,
    primary key (chat_id, day, user_id)
);
create index day_senders_user on day_senders (user_id, day);

-- 64-bit hashes of normalised texts, kept 48 hours for duplicate detection.
create table text_hashes (
    chat_id bigint      not null,
    hash    bigint      not null,
    seen_at timestamptz not null,
    primary key (chat_id, hash)
);

create table members_seen (
    chat_id    bigint      not null,
    user_id    bigint      not null,
    is_bot     boolean     not null default false,
    deleted    boolean     not null default false,
    new_id     boolean     not null default false,
    joined_at  timestamptz,
    left_at    timestamptz,
    first_seen timestamptz not null default now(),
    primary key (chat_id, user_id)
);
create index members_seen_joined on members_seen (chat_id, joined_at);

create table owners_started (
    user_id    bigint primary key,
    started_at timestamptz not null default now()
);

create table asks (
    id          bigserial primary key,
    ask_id      text        not null unique,
    campaign    bigint      not null,
    chat_id     bigint      not null,
    owner       bigint      not null,
    state       text        not null default 'pending',
    message_id  bigint      not null default 0,
    expires_at  timestamptz not null,
    created_at  timestamptz not null default now(),
    answered_at timestamptz
);
create index asks_pending on asks (expires_at) where state = 'pending';

create table posts (
    key        text primary key,
    campaign   bigint      not null,
    chat_id    bigint      not null,
    message_id bigint      not null,
    posted_at  timestamptz not null default now()
);

create table reports (
    chat_id      bigint      not null,
    day          date        not null,
    score        int         not null,
    published_at timestamptz not null default now(),
    primary key (chat_id, day)
);
