-- 0007_short_shared.sql: short answers with their buttons, one answer for
-- everybody while it holds, and wishes for later. Expand-only.

alter table knowledge add column topic    text   not null default '';
alter table knowledge add column keywords text[] not null default '{}';
alter table knowledge add column wordings text[] not null default '{}';
alter table knowledge add column next     text[] not null default '{}';
alter table knowledge add column more     text   not null default '';
-- shown is the answer as it was given, when that is not the answer column.
alter table knowledge add column shown    text   not null default '';
create index knowledge_keywords on knowledge using gin (keywords);
create index knowledge_wordings on knowledge using gin (wordings);

-- What an answer's buttons open, and the pages it came from.
create table answers (
    id         bigserial primary key,
    chat_id    bigint not null,
    user_id    bigint not null,
    message_id bigint not null default 0,
    entry_id   bigint not null default 0,
    data       jsonb not null,
    created_at timestamptz not null
);
create index answers_message on answers (chat_id, message_id);
create index answers_talk on answers (chat_id, user_id, id);
create index answers_age on answers (created_at);

-- A reminder may carry a live lookup, repeat daily, and wait for its place.
alter table reminders add column tool       text        not null default '';
alter table reminders add column args       text        not null default '';
alter table reminders add column daily      boolean     not null default false;
alter table reminders add column origin_msg bigint      not null default 0;
alter table reminders add column ask_msg    bigint      not null default 0;
-- ask_until is set while a button of the wish has not been pressed, asking says
-- which: 'place' or 'time'.
alter table reminders add column ask_until  timestamptz;
alter table reminders add column asking     text        not null default '';
alter table reminders add column asker      text        not null default '';
alter table reminders add column lang       text        not null default '';
-- planned_at is the time asked for, kept while a failed lookup is retried.
alter table reminders add column planned_at timestamptz;

grant select, insert, update, delete on answers to nilagent_app;
grant usage on sequence answers_id_seq to nilagent_app;
