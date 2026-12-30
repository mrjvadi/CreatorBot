-- A persistent per-person window shared by private and group questions.
-- Existing settings omit five_hour_limit, leaving this quota disabled.
alter table people add column five_hour_started timestamptz;
alter table people add column five_hour_count integer not null default 0 check (five_hour_count >= 0);
