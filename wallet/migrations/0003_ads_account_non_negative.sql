-- 0003_ads_account_non_negative.sql — the ads escrow may no longer go negative.
--
-- system:ads:CREDIT was opened with allow_negative = true so that ads payouts
-- could be tried before anyone had funded anything (G-32). That let a payout
-- be paid with money no advertiser ever collected. The account now holds only
-- what advertisers paid into campaign budgets, and the database refuses to
-- record a balance below zero (balance_never_negative_unless_allowed).
--
-- Accounts named system:ads:* that do not exist yet are left alone: walletd
-- opens them non-negative at startup.
--
-- IF AN ACCOUNT IS OVERDRAWN. A balance already below zero cannot be flagged
-- non-negative: the CHECK on balances would (rightly) refuse. This migration
-- does not fail and does not touch the ledger. It leaves that account as it is,
-- raises a WARNING naming it and the deficit, and walletd logs the same at
-- startup. The deficit is money paid out that nobody paid in. To close it,
-- either fund the account with a transfer for at least the deficit, or in a
-- dev database reset the ledger; then run this file again. It is idempotent:
-- an account already non-negative is skipped, so re-running is always safe.
--
-- system:treasury:* and chain:ton / issue:credit are not touched; they stand
-- for money entering from outside this ledger.

begin;

do $$
declare
    a record;
begin
    for a in
        select acc.id, acc.allow_negative, coalesce(b.minor, 0) as minor
          from accounts acc
          left join balances b on b.account_id = acc.id
         where acc.id like 'system:ads:%'
           and acc.type = 'system'
           and acc.allow_negative
         order by acc.id
         for update of acc
    loop
        if a.minor < 0 then
            raise warning 'account % is overdrawn by % minor units; left negative-capable. Fund it for at least that amount, then re-run 0003.',
                a.id, -a.minor;
        else
            update accounts set allow_negative = false where id = a.id;
            raise notice 'account % is now non-negative', a.id;
        end if;
    end loop;
end $$;

commit;
