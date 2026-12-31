-- The name and username a Telegram user shows, as the platform bots saw them
-- on /start, so the operator's user list shows a person and not only a
-- numeric id. Nullable: users recorded before this stay nameless until they
-- start a platform bot again, and a user may have no username at all.
alter table creatorbot_users
    add column first_name text,
    add column last_name text,
    add column username text;
