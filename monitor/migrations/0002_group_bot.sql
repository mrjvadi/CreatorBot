-- 0002_group_bot.sql: what the group bot keeps, and the services an operator
-- removed on purpose.

-- Every command and button of an allowed person, with who did it.
create table actions (
    id        bigserial primary key,
    at        timestamptz not null,
    user_id   bigint not null,
    user_name text not null default '',
    chat_id   bigint not null default 0,
    action    text not null,
    target    text not null default '',
    result    text not null
);
create index actions_at on actions (at desc);

-- People the bot has seen write or be replied to: Telegram gives a bot no way
-- to turn a @username into an id.
create table seen_users (
    telegram_id bigint primary key,
    username    text not null,
    seen_at     timestamptz not null
);
create index seen_users_name on seen_users (lower(username));

-- A central service removed on purpose: its health address is not reported as
-- down again until it answers.
create table forgotten (
    name text primary key,
    at   timestamptz not null
);

grant select, insert, update, delete on actions, seen_users, forgotten to monitor_app;
grant usage on all sequences in schema public to monitor_app;
