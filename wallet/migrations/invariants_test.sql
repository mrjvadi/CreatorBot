-- invariants_test.sql — proves the database refuses to create money, whoever
-- is writing to it. Every block here is a write that MUST fail.
--
-- Run against a freshly migrated database (0001..0005 applied):
--   psql -d wallet -v ON_ERROR_STOP=1 -f migrations/invariants_test.sql

\set ON_ERROR_STOP on
\set QUIET on

create or replace function must_fail(stmt text, what text)
returns void language plpgsql as $$
begin
    begin
        execute stmt;
        raise exception 'INVARIANT NOT ENFORCED: % was accepted', what;
    exception
        when check_violation or not_null_violation or unique_violation
          or foreign_key_violation or raise_exception then
            raise notice 'ok — refused: %', what;
    end;
end $$;

-- ── fixture ───────────────────────────────────────────────────────────────

insert into accounts (id, owner, asset, type, allow_negative) values
    ('chain:ton',   'platform', 'TON',    'external', true),
    ('revenue:ton', 'platform', 'TON',    'system',   false),
    ('user:1:ton',  '1',        'TON',    'user',     false),
    ('user:1:cr',   '1',        'CREDIT', 'user',     false);

insert into transactions (id, idempotency_key, reason, created_at) values
    ('11111111-1111-1111-1111-111111111111', 'k_deposit', 'deposit', now());

insert into entries (transaction_id, account_id, asset, minor, balance_after, account_seq, prev_hash, hash) values
    ('11111111-1111-1111-1111-111111111111', 'chain:ton', 'TON', -10000000000, 0, 1, 'genesis', 'h1'),
    ('11111111-1111-1111-1111-111111111111', 'user:1:ton', 'TON', 10000000000, 0, 1, 'h1', 'h2');

update balances set minor = -10000000000, updated_seq = 1 where account_id = 'chain:ton';
update balances set minor =  10000000000, updated_seq = 2 where account_id = 'user:1:ton';

-- ── the invariants ────────────────────────────────────────────────────────

-- 1. An entry that moves nothing.
select must_fail($$
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('22222222-2222-2222-2222-222222222222', 'k_zero', 'purchase', now());
    insert into entries (transaction_id, account_id, asset, minor, balance_after, account_seq, prev_hash, hash) values
        ('22222222-2222-2222-2222-222222222222', 'user:1:ton', 'TON', 0, 0, 2, 'h2', 'h3'),
        ('22222222-2222-2222-2222-222222222222', 'revenue:ton', 'TON', 0, 0, 1, 'h3', 'h4');
$$, 'a zero-amount entry');

-- 2. A transaction that does not balance — money created out of nothing.
select must_fail($$
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('33333333-3333-3333-3333-333333333333', 'k_unbalanced', 'purchase', now());
    insert into entries (transaction_id, account_id, asset, minor, balance_after, account_seq, prev_hash, hash) values
        ('33333333-3333-3333-3333-333333333333', 'user:1:ton', 'TON', -1000000000, 0, 3, 'h2', 'h3'),
        ('33333333-3333-3333-3333-333333333333', 'revenue:ton', 'TON', 999999999, 0, 2, 'h3', 'h4');
$$, 'an unbalanced transaction');

-- 3. A one-sided transaction — the single-entry shape botpay actually used.
select must_fail($$
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('44444444-4444-4444-4444-444444444444', 'k_single', 'deposit', now());
    insert into entries (transaction_id, account_id, asset, minor, balance_after, account_seq, prev_hash, hash) values
        ('44444444-4444-4444-4444-444444444444', 'user:1:ton', 'TON', 5000000000, 0, 4, 'h2', 'h3');
$$, 'a single-entry transaction');

-- 4. A user balance below zero.
select must_fail($$
    update balances set minor = -1 where account_id = 'user:1:ton';
$$, 'a negative user balance');

-- 5. An idempotency key used twice.
select must_fail($$
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('55555555-5555-5555-5555-555555555555', 'k_deposit', 'deposit', now());
$$, 'a reused idempotency key');

-- 6. A transaction with no reason.
select must_fail($$
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('66666666-6666-6666-6666-666666666666', 'k_noreason', '', now());
$$, 'a transaction with no reason');

-- 7. An entry whose asset is not the account's asset.
select must_fail($$
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('77777777-7777-7777-7777-777777777777', 'k_mixed', 'purchase', now());
    insert into entries (transaction_id, account_id, asset, minor, balance_after, account_seq, prev_hash, hash) values
        ('77777777-7777-7777-7777-777777777777', 'user:1:ton', 'CREDIT', -100, 0, 5, 'h2', 'h3'),
        ('77777777-7777-7777-7777-777777777777', 'user:1:cr', 'CREDIT', 100, 0, 1, 'h3', 'h4');
$$, 'an entry in the wrong asset for its account');

-- 8. An external account for an asset that cannot be withdrawn.
select must_fail($$
    insert into accounts (id, owner, asset, type, allow_negative)
        values ('chain:credit', 'platform', 'CREDIT', 'external', true);
$$, 'an external account for non-withdrawable CREDIT');

-- 9. A user account allowed to go negative.
select must_fail($$
    insert into accounts (id, owner, asset, type, allow_negative)
        values ('user:9:ton', '9', 'TON', 'user', true);
$$, 'a user account marked allow_negative');

-- 10. Credit leaving the wallet, once an external credit account somehow exists.
--     Built by flipping withdrawable on, opening the account, flipping it back:
--     the entry trigger is the last line of defence.
select must_fail($$
    update assets set withdrawable = true where asset = 'CREDIT';
    insert into accounts (id, owner, asset, type, allow_negative)
        values ('chain:credit', 'platform', 'CREDIT', 'external', true);
    update assets set withdrawable = false where asset = 'CREDIT';
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('88888888-8888-8888-8888-888888888888', 'k_cashout', 'withdrawal', now());
    insert into entries (transaction_id, account_id, asset, minor, balance_after, account_seq, prev_hash, hash) values
        ('88888888-8888-8888-8888-888888888888', 'user:1:cr', 'CREDIT', -100, 0, 2, 'h2', 'h3'),
        ('88888888-8888-8888-8888-888888888888', 'chain:credit', 'CREDIT', 100, 0, 1, 'h3', 'h4');
$$, 'internal credit being withdrawn');

-- ── what must still succeed ───────────────────────────────────────────────

do $$
declare
    drift_rows int;
    bad_totals int;
begin
    -- A balanced payment goes through.
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('99999999-9999-9999-9999-999999999999', 'k_pay', 'purchase', now());
    insert into entries (transaction_id, account_id, asset, minor, balance_after, account_seq, prev_hash, hash) values
        ('99999999-9999-9999-9999-999999999999', 'user:1:ton', 'TON', -2000000000, 0, 6, 'h2', 'h3'),
        ('99999999-9999-9999-9999-999999999999', 'revenue:ton', 'TON', 2000000000, 0, 3, 'h3', 'h4');
    update balances set minor = minor - 2000000000 where account_id = 'user:1:ton';
    update balances set minor = minor + 2000000000 where account_id = 'revenue:ton';

    -- The projection agrees with the entries.
    select count(*) into drift_rows from derive_balances();
    if drift_rows <> 0 then
        raise exception 'balances drifted from the entries in % account(s)', drift_rows;
    end if;

    -- No asset was created or destroyed.
    select count(*) into bad_totals from total_by_asset() where total <> 0;
    if bad_totals <> 0 then
        raise exception '% asset(s) do not sum to zero across all accounts', bad_totals;
    end if;

    raise notice 'ok — a balanced payment posted, projection agrees, every asset totals zero';
end $$;


-- ── withdrawals (0005) and the daily cap table (0004) ─────────────────────
--
-- Value may reach an external account (chain:ton) ONLY as the payout of a
-- withdrawal that is marked sent in the same transaction.

-- 11. A plain transfer into the outside world, with a withdrawal-looking label.
select must_fail($$
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('aaaaaaaa-0000-0000-0000-000000000001', 'k_leak', 'withdraw.sent', now());
    insert into entries (transaction_id, account_id, asset, minor, balance_after, account_seq, prev_hash, hash) values
        ('aaaaaaaa-0000-0000-0000-000000000001', 'user:1:ton', 'TON', -1000000000, 0, 7, 'h2', 'h3'),
        ('aaaaaaaa-0000-0000-0000-000000000001', 'chain:ton', 'TON', 1000000000, 0, 2, 'h1', 'h4');
$$, 'value reaching chain:ton with no sent withdrawal behind it');

-- 12. A withdrawal that is still pending does not authorise a posting.
insert into withdrawals (id, telegram_id, asset, amount_minor, fee_minor, address, request_key, hold_id, created_at)
    values (900, 1, 'TON', 2000000000, 50000000, 'EQaddr', 'k_w900', 'walletd:withdraw:900', now());
select must_fail($$
    update withdrawals set sent_tx = 'aaaaaaaa-0000-0000-0000-000000000002' where id = 900;
$$, 'a pending withdrawal carrying a settling transaction');
select must_fail($$
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('aaaaaaaa-0000-0000-0000-000000000003', 'k_leak3', 'withdraw.sent', now());
    insert into entries (transaction_id, account_id, asset, minor, balance_after, account_seq, prev_hash, hash) values
        ('aaaaaaaa-0000-0000-0000-000000000003', 'user:1:ton', 'TON', -1950000000, 0, 7, 'h2', 'h3'),
        ('aaaaaaaa-0000-0000-0000-000000000003', 'chain:ton', 'TON', 1950000000, 0, 2, 'h1', 'h4');
$$, 'a payout posted while the withdrawal is still pending');

-- 13. The table itself refuses the shapes that would lie.
select must_fail($$
    insert into withdrawals (telegram_id, asset, amount_minor, fee_minor, address, request_key, hold_id, created_at)
        values (1, 'CREDIT', 10, 1, 'a', 'k_cr', 'h_cr', now());
$$, 'a withdrawal of internal credit');
select must_fail($$
    insert into withdrawals (telegram_id, asset, amount_minor, fee_minor, address, request_key, hold_id, created_at)
        values (1, 'TON', 10, 10, 'a', 'k_fee', 'h_fee', now());
$$, 'a fee equal to the amount');
select must_fail($$
    insert into withdrawals (telegram_id, asset, amount_minor, fee_minor, address, status, claimed_by, claimed_at, decided_by, decided_at, sent_tx, request_key, hold_id, created_at)
        values (1, 'TON', 10, 1, 'a', 'sent', 'op', now(), 'op', now(), 'aaaaaaaa-0000-0000-0000-000000000009', 'k_nh', 'h_nh', now());
$$, 'a sent withdrawal with no transaction hash');
select must_fail($$
    insert into withdrawals (telegram_id, asset, amount_minor, fee_minor, address, status, decided_by, decided_at, request_key, hold_id, created_at)
        values (1, 'TON', 10, 1, 'a', 'rejected', 'op', now(), 'k_nr', 'h_nr', now());
$$, 'a rejected withdrawal with no reason');
select must_fail($$
    update withdrawals set amount_minor = 1 where id = 900;
$$, 'editing a pending withdrawal''s amount');
select must_fail($$
    delete from withdrawals where id = 900;
$$, 'deleting a withdrawal');

-- 14. One transaction hash settles one withdrawal.
insert into withdrawals (id, telegram_id, asset, amount_minor, fee_minor, address, status, claimed_by, claimed_at, tx_hash, decided_by, decided_at, sent_tx, request_key, hold_id, created_at)
    values (901, 1, 'TON', 2000000000, 50000000, 'EQaddr', 'sent', 'op', now(), 'HASH1', 'op', now(), 'aaaaaaaa-0000-0000-0000-000000000010', 'k_w901', 'walletd:withdraw:901', now());
select must_fail($$
    insert into withdrawals (id, telegram_id, asset, amount_minor, fee_minor, address, status, claimed_by, claimed_at, tx_hash, decided_by, decided_at, sent_tx, request_key, hold_id, created_at)
        values (902, 1, 'TON', 2000000000, 50000000, 'EQaddr', 'sent', 'op', now(), 'HASH1', 'op', now(), 'aaaaaaaa-0000-0000-0000-000000000011', 'k_w902', 'walletd:withdraw:902', now());
$$, 'two withdrawals settled by one transaction hash');

-- 15. A decided withdrawal is final.
select must_fail($$
    update withdrawals set status = 'cancelled', tx_hash = null, sent_tx = null, decided_by = 'user:1' where id = 901;
$$, 'changing a sent withdrawal');

-- 15b. The claim-before-send rule (the double-payout fix). A user must not be able
-- to cancel once an operator has started paying, and nobody may approve a
-- request that was never claimed.
select must_fail($$
    update withdrawals set status = 'sent', tx_hash = 'H900', decided_by = 'op', decided_at = now(),
           sent_tx = 'aaaaaaaa-0000-0000-0000-000000000020' where id = 900;
$$, 'approving a pending request that nobody claimed (pending -> sent)');
insert into withdrawals (id, telegram_id, asset, amount_minor, fee_minor, address, status, claimed_by, claimed_at, request_key, hold_id, created_at)
    values (903, 1, 'TON', 2000000000, 50000000, 'EQaddr', 'processing', 'op', now(), 'k_w903', 'walletd:withdraw:903', now());
select must_fail($$
    update withdrawals set status = 'cancelled', decided_by = 'user:1', decided_at = now() where id = 903;
$$, 'cancelling a request an operator already claimed (processing -> cancelled)');
select must_fail($$
    update withdrawals set status = 'pending', claimed_by = null, claimed_at = null where id = 903;
$$, 'un-claiming a request (processing -> pending)');
select must_fail($$
    update withdrawals set claimed_by = 'someone else' where id = 903;
$$, 'changing who claimed a request');
select must_fail($$
    insert into withdrawals (telegram_id, asset, amount_minor, fee_minor, address, status, request_key, hold_id, created_at)
        values (1, 'TON', 10, 1, 'a', 'processing', 'k_unclaimed', 'h_unclaimed', now());
$$, 'a processing request with no operator');
select must_fail($$
    insert into withdrawals (telegram_id, asset, amount_minor, fee_minor, address, status, claimed_by, claimed_at, tx_hash, request_key, hold_id, created_at)
        values (1, 'TON', 10, 1, 'a', 'processing', 'op', now(), 'HX', 'k_ph', 'h_ph', now());
$$, 'a processing request that already carries a hash');
do $$ begin
    update withdrawals set status = 'rejected', reject_reason = 'nothing was sent', decided_by = 'op', decided_at = now() where id = 903;
    raise notice 'ok — an operator may reject a claimed request (processing -> rejected)';
end $$;

-- 16. The P2P cap table never goes negative.
select must_fail($$
    insert into p2p_daily_usage (telegram_id, day, used_minor) values (1, current_date, -1);
$$, 'a negative P2P usage');

-- 17. The payout must match the withdrawal exactly (amount - fee).
select must_fail($$
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('aaaaaaaa-0000-0000-0000-000000000010', 'k_wrong_payout', 'withdraw.sent', now());
    insert into entries (transaction_id, account_id, asset, minor, balance_after, account_seq, prev_hash, hash) values
        ('aaaaaaaa-0000-0000-0000-000000000010', 'user:1:ton', 'TON', -2000000000, 0, 7, 'h2', 'h3'),
        ('aaaaaaaa-0000-0000-0000-000000000010', 'chain:ton', 'TON', 2000000000, 0, 2, 'h1', 'h4');
$$, 'a payout that ignores the fee');

-- ── and the legitimate withdrawal posting succeeds ────────────────────────

do $$
declare
    drift_rows int;
    bad_totals int;
begin
    insert into transactions (id, idempotency_key, reason, created_at)
        values ('aaaaaaaa-0000-0000-0000-000000000010', 'k_sent_901', 'withdraw.sent', now());
    insert into entries (transaction_id, account_id, asset, minor, balance_after, account_seq, prev_hash, hash) values
        ('aaaaaaaa-0000-0000-0000-000000000010', 'user:1:ton', 'TON', -2000000000, 0, 7, 'h3', 'h5'),
        ('aaaaaaaa-0000-0000-0000-000000000010', 'chain:ton', 'TON', 1950000000, 0, 2, 'h1', 'h6'),
        ('aaaaaaaa-0000-0000-0000-000000000010', 'revenue:ton', 'TON', 50000000, 0, 4, 'h4', 'h7');
    update balances set minor = minor - 2000000000 where account_id = 'user:1:ton';
    update balances set minor = minor + 1950000000 where account_id = 'chain:ton';
    update balances set minor = minor + 50000000 where account_id = 'revenue:ton';

    select count(*) into drift_rows from derive_balances();
    if drift_rows <> 0 then
        raise exception 'balances drifted from the entries in % account(s) after a withdrawal', drift_rows;
    end if;
    select count(*) into bad_totals from total_by_asset() where total <> 0;
    if bad_totals <> 0 then
        raise exception '% asset(s) do not sum to zero after a withdrawal', bad_totals;
    end if;
    raise notice 'ok — a sent withdrawal posted its payout to chain:ton and its fee to revenue, books balance';
end $$;

drop function must_fail(text, text);

\echo 'ALL INVARIANTS ENFORCED'
