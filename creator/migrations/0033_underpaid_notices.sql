-- 0033: a notice for an underpaid top-up.
--
-- The TON watcher records a transfer below the requested amount as
-- ton_deposits.outcome = 'underpaid' and credits nothing; the customer heard
-- nothing. creatord now tells them once per such deposit, with the same
-- claim-before-send rule as topup_notices (0015), keyed by the transaction.
--
-- Deposits recorded before this migration are marked given up here, so
-- deploying it does not announce old ones. Additive.

begin;

create table underpaid_notices (
    tx_hash     text        primary key references ton_deposits(tx_hash) on delete cascade,
    claimed_at  timestamptz not null,
    sent_at     timestamptz,
    gave_up_at  timestamptz,
    gave_up_why text,

    constraint an_underpaid_notice_is_sent_or_given_up_not_both check (sent_at is null or gave_up_at is null)
);

insert into underpaid_notices (tx_hash, claimed_at, gave_up_at, gave_up_why)
select tx_hash, now(), now(), 'recorded before notices existed'
  from ton_deposits
 where outcome = 'underpaid';

commit;
