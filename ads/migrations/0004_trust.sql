-- 0004: trust — a bot's payout can be held for a person to look at.
--
-- communitySystem's fraud-engine, reduced to what the ads service can see
-- for itself: a score per bot from its memberships (short stays, bursts,
-- accounts that quick-leave everywhere), and one consequence — a daily
-- settlement whose score is under the operator's threshold is opened
-- 'held' instead of 'pending'. The operator releases it (paid as usual)
-- or voids it (renter unpaid, advertisers' spend given back to their
-- budgets; the stays stay paid_minor so they never earn again).

begin;

alter table settings
    add column hold_below_score integer not null default 40
        check (hold_below_score between 0 and 100);

alter table instances
    add column trust_score   integer,
    add column trust_reasons text[] not null default '{}',
    add column trust_at      timestamptz;

alter table settlements
    drop constraint settlements_state_check,
    add constraint settlements_state_check check (state in ('pending', 'paid', 'held', 'voided')),
    add column score   integer,
    add column reasons text[] not null default '{}';

create index settlements_held on settlements (created_at) where state = 'held';

-- A campaign's "spent" is its budget's ceiling; a voided settlement gives
-- the spend back (never below zero).
alter table campaigns
    add constraint spent_not_negative check (spent_minor >= 0);

commit;
