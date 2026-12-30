-- 0003: free bots are paid, but less.
--
-- Until now a free-plan bot earned nothing from the platform's seats: the
-- seats were the rent. Now every bot is paid for the members it sends,
-- and a free bot's renter receives a share of it (the platform keeps the
-- rest as rent on top of the fee). The share is one number in settings,
-- so the operator sets it on the Pricing page like the fee.

alter table settings
    add column free_share_bps integer not null default 5000
        check (free_share_bps between 0 and 10000);
