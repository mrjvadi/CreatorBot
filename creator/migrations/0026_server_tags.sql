-- 0026: server tags and plan tags (PACKAGES.md section 4, S1-S6).
--
-- Expand-only. A server carries zero or more free-form tags; a plan carries
-- zero or more server tags it may be installed on. A plan with tags installs
-- only on a server sharing at least one; a plan without tags installs only on
-- servers whose accept_untagged is true (the default, so every server that
-- exists today keeps taking every plan it took before).
--
-- placement_role (0021) is untouched: free/paid rows keep working; tags are
-- the main control and the role only keeps what is still useful (general,
-- backup) in the panel.
--
-- max_per_user bounds how many live bots one user may have of one plan at the
-- same time (NULL = no limit, which is every plan that exists today).

begin;

alter table servers
    add column tags text[] not null default '{}',
    add column accept_untagged boolean not null default true;

alter table plans
    add column server_tags text[] not null default '{}',
    add column max_per_user int check (max_per_user is null or max_per_user >= 1);

alter table servers add constraint server_tags_are_clean
    check (array_position(tags, '') is null and array_position(tags, null) is null);
alter table plans add constraint plan_tags_are_clean
    check (array_position(server_tags, '') is null and array_position(server_tags, null) is null);

commit;
