-- Ambient group text is an operator inbox only, never model history.
create table muse_ambient (
 id bigserial primary key,
 chat_id bigint not null check (chat_id < 0),
 user_id bigint not null check (user_id > 0),
 content text not null,
 created_at timestamptz not null
);
create index muse_ambient_age on muse_ambient(created_at desc, id desc);
grant select,insert,update,delete on muse_ambient to nilagent_app;
grant usage on sequence muse_ambient_id_seq to nilagent_app;
