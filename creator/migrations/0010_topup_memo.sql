-- 0010: a top-up carries a random memo, "TP-<uuid v4>".
--
-- The payer writes the memo in the TON transfer comment and the deposit
-- watcher (0009, wallet/TONWATCH.md) finds the request by it. The sequential
-- id stays the internal key: it is guessable, a uuid is not, so one payer
-- cannot aim a transfer at another payer's request.
--
-- Existing rows are backfilled; creator generates the memo for new ones.
-- Additive for an older creator: it never selects or writes the column, and the
-- default below keeps its inserts valid.

begin;

alter table topups add column memo text;
update topups set memo = 'TP-' || gen_random_uuid() where memo is null;
alter table topups alter column memo set not null;
alter table topups alter column memo set default 'TP-' || gen_random_uuid();
alter table topups add constraint topups_memo_shape
    check (memo ~ '^TP-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$');
create unique index topups_memo on topups (memo);

commit;
