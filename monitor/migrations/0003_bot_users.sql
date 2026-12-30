-- 0003_bot_users.sql: how many users a bot says it has; null while unknown.

alter table components add column users integer check (users >= 0);
