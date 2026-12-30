-- 0009: one verification system for every source — a bot's quality multiplier.
--
-- A bot is scored daily by the same code as a publisher's chat (internal/trust).
-- q (0..1) moves one step a day toward what the score deserves and multiplies
-- the renter's pay; blocked is set when the label is suspicious or worse and
-- means: payout held, no new platform seats. Every existing bot starts at q = 1
-- and unblocked, so nothing changes until the signals say so.
--
-- Expand-only: two columns with defaults.

alter table instances
    add column q       double precision not null default 1 check (q between 0 and 1),
    add column blocked boolean          not null default false;
