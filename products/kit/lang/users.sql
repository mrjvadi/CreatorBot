-- What a user chose as their language (products/kit/lang). Paste into the
-- product's migration after replacing CURRENT_INSTANCE and APP_ROLE. It only
-- adds a table.
create table bot_user_lang (
    instance_id text   not null default CURRENT_INSTANCE(),
    user_id     bigint not null,
    lang        text   not null check (lang ~ '^[a-z]{2,8}$'),
    primary key (instance_id, user_id)
);

alter table bot_user_lang enable row level security;
alter table bot_user_lang force row level security;
create policy bot_user_lang_tenant on bot_user_lang
    using (instance_id = CURRENT_INSTANCE())
    with check (instance_id = CURRENT_INSTANCE());
grant select, insert, update, delete on bot_user_lang to APP_ROLE;
