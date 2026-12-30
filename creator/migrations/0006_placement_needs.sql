-- 0006: placement requirements per product, not per deployment.
--
-- How much memory an instance needs is a property of the build, so it lives on
-- the version. Where it runs is a commercial decision (a plan sold for a
-- region), so it lives on the plan. Zero and the empty string mean "use the
-- service default", which keeps every row that exists today behaving as it
-- did (REVIEW 3.6).

begin;

alter table product_versions
    add column if not exists memory_mb bigint not null default 0 check (memory_mb >= 0);

alter table plans
    add column if not exists region text not null default '';

commit;
