-- 0015: top-up notices.
--
-- creatord tells a customer, in Telegram, when a top-up of theirs has been
-- credited (by the TON watcher or by an operator) and when an operator has
-- rejected one. Each decision is announced at most once: the sweeper claims
-- the row BEFORE it sends (insert ... on conflict do nothing), the same way
-- instance_notices (0014) works, so two creatord replicas or a restart in the
-- middle of a sweep cannot send it twice. A failed send never touches the
-- top-up: the credit was already made by the time a notice is considered.
--
--   kind        approved | rejected  (the state the top-up was decided into)
--   claimed_at  when a sweeper took it
--   sent_at     set after Telegram accepted it
--   gave_up_at  set when Telegram refused for good (blocked, chat not found)
--
-- Top-ups decided before this migration are marked given up here, so
-- deploying it does not announce old decisions.

begin;

create table topup_notices (
    topup_id    bigint      not null references topups(id) on delete cascade,
    kind        text        not null check (kind in ('approved', 'rejected')),
    claimed_at  timestamptz not null,
    sent_at     timestamptz,
    gave_up_at  timestamptz,
    gave_up_why text,

    primary key (topup_id, kind),
    constraint a_topup_notice_is_sent_or_given_up_not_both check (sent_at is null or gave_up_at is null)
);

insert into topup_notices (topup_id, kind, claimed_at, gave_up_at, gave_up_why)
select id, state::text, now(), now(), 'decided before notices existed'
  from topups
 where state in ('approved', 'rejected');

commit;
