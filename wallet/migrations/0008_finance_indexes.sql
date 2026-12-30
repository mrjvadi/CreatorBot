-- 0008: indexes for the operator's finance pages. They let the ledger's
-- per-transaction and per-account sums be read from the index alone, and the
-- list of reasons without reading every transaction. Additive.

begin;

create index entries_transaction_sums on entries (transaction_id) include (account_id, asset, minor, seq);
create index entries_account_sums on entries (account_id) include (asset, minor, transaction_id);
create index transactions_reason_idx on transactions (reason);

commit;
