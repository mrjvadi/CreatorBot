-- 0005_asset_ton.sql — ads is quoted in TON, not CREDIT.
--
-- The wallet's payer quotes every price in TON (the last asset in its spend
-- order) and spends internal CREDIT first, at parity, so that the CREDIT/TON
-- split of what is moved is preserved. A transfer quoted in CREDIT is refused
-- by the payer ("price is in CREDIT but this payer quotes in TON"), so with the
-- old default ('CREDIT') no campaign could ever be funded, nor any renter paid.
-- Run against a real walletd, that is what the ads end-to-end test found.
--
-- Quoting in TON loses nothing: an advertiser's credit is still spent first
-- (it lands in system:ads:CREDIT), and CREDIT stays non-withdrawable because the
-- wallet, not ads, decides what a payout is drawn from. TON and CREDIT share
-- the same 9-decimal scale, so relabelling an amount keeps its value.
--
-- Existing rows labelled CREDIT are relabelled: campaigns (price/budget are
-- minor units of that asset), the settings row and any settlement not yet
-- paid. Paid settlements are history and keep their label. Idempotent.

begin;

alter table settings alter column asset set default 'TON';
update settings  set asset = 'TON'       where asset = 'CREDIT';
update campaigns set price_asset = 'TON' where price_asset = 'CREDIT';
update settlements set asset = 'TON'     where asset = 'CREDIT' and state in ('pending', 'held');

commit;
