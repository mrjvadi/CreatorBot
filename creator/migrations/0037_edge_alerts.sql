-- 0037: when a tunnel key was replaced, so the monitor can say so
-- (edge/SPEC-FLEET.md step 4).
--
-- Additive: nullable columns, so the creator before it keeps working against
-- the migrated database.

begin;

alter table edge_servers add column key_changed_at timestamptz;
alter table edge_settings add column main_key_changed_at timestamptz;

commit;
