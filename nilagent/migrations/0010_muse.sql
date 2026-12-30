alter table turns add column muse_pair uuid;
create unique index turns_muse_pair on turns(muse_pair,role) where muse_pair is not null;
create table muse_changes(version bigint primary key, at timestamptz not null, before_policy jsonb not null, after_policy jsonb not null);
grant select,insert on muse_changes to nilagent_app;
