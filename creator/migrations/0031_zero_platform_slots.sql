-- 0031: an operator may take every platform button off a free bot.
--
-- A new free instance still starts with one; only the floor is lifted. Nothing
-- stored changes. Expand-only: a constraint is removed.

alter table instances drop constraint free_instances_keep_a_platform_slot;
