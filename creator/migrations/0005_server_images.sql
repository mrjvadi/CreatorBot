-- 0005: which images a server holds.
--
-- agentmanager never pulls: an image has to be on the machine before a
-- container can start from it. The heartbeat already lists what each server
-- holds; creator now keeps it so placement can refuse a server that cannot
-- run the version being sold (REVIEW 3.5), instead of finding out after the
-- money is held and the purchase is sitting in provisioning.

begin;

alter table servers add column if not exists images text[] not null default '{}';

commit;
