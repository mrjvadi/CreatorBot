-- 0014: expiry notices.
--
-- creatord tells a customer, in Telegram, before a bot of theirs stops. Each
-- notice point is sent at most once per instance per expiry: the sweeper
-- claims the row (insert ... on conflict do nothing) BEFORE it sends, so two
-- creatord replicas, or a restart in the middle of a sweep, cannot send it
-- twice. A renewal moves expires_at, so the next term has its own notices.
--
--   kind        d7, d3, d1  — that many days before expires_at
--               grace       — the term ended, the grace period is running
--               stopped     — the grace ended and the instance is stopped
--   claimed_at  when a sweeper took it
--   sent_at     set after Telegram accepted it
--   gave_up_at  set when Telegram refused for good (user blocked the bot,
--               chat not found): the claim stays so it is not retried
--
-- A transient failure deletes the claim (retried at the next sweep). A claim
-- that never reached sent_at or gave_up_at because the process died is taken
-- over by the next sweeper once it is older than the stale window.

begin;

create table instance_notices (
    instance_id text        not null references instances(id),
    kind        text        not null check (kind in ('d7', 'd3', 'd1', 'grace', 'stopped')),
    expires_at  timestamptz not null,
    claimed_at  timestamptz not null,
    sent_at     timestamptz,
    gave_up_at  timestamptz,
    gave_up_why text,

    primary key (instance_id, kind, expires_at),
    constraint a_notice_is_sent_or_given_up_not_both check (sent_at is null or gave_up_at is null)
);

commit;
