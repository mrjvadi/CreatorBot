-- 0011: a top-up being paid is 'crediting', not 'pending'.
--
-- Approving used to be: credit the wallet, then mark approved. An operator who
-- rejected the same request between those two steps won the second one and left
-- a request 'rejected' that the user had been paid for. The deposit watcher
-- makes that window real (the chain pays while an operator is looking).
--
-- Now an approval first CLAIMS the request (pending -> crediting, a guarded
-- update), then credits with the same key topup:<id>, then marks it approved.
-- A reject is allowed only from 'pending', so it cannot land once a claim
-- exists. A claim left behind by a crash is finished by repeating the keyed
-- credit (operator click or the watcher's resume pass); a permanent wallet
-- refusal puts it back to 'pending' with a note.
--
-- 0009 and 0010 are not edited: they may already be applied.
--
-- The new value is only compared as text below, because PostgreSQL does not
-- let a value added in a transaction be used in that same transaction.

begin;

alter type topup_state add value if not exists 'crediting';

-- 'crediting' is undecided: it has no decided_at, like 'pending'.
alter table topups drop constraint decided_topups_say_when;
alter table topups add constraint decided_topups_say_when
    check ((state::text in ('pending', 'crediting')) = (decided_at is null));

-- A deposit whose credit the wallet refused for good.
alter table ton_deposits drop constraint ton_deposits_outcome_check;
alter table ton_deposits add constraint ton_deposits_outcome_check check (outcome in (
    'pending_credit', 'credited', 'underpaid', 'no_memo', 'unknown_memo',
    'already_decided', 'bounced', 'aborted', 'wrong_asset',
    'predates_request', 'not_final', 'wallet_refused'));

commit;
