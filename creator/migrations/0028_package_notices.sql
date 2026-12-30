-- 0028: expiry notices for packages.
--
-- A package with N bots used to send N expiry notices per stage (one per bot,
-- 0014), each with a "renew" button that the package refuses. A package now
-- gets ONE notice per stage, claimed in this table exactly as 0014 claims a
-- bot's notice (claim before send; transient failure deletes the claim; a
-- permanent refusal keeps it as given up). Bots inside a package no longer
-- get notices of their own.

begin;

create table package_notices (
    package_id  text        not null references packages(id),
    kind        text        not null check (kind in ('d7', 'd3', 'd1', 'grace', 'stopped')),
    expires_at  timestamptz not null,
    claimed_at  timestamptz not null,
    sent_at     timestamptz,
    gave_up_at  timestamptz,
    gave_up_why text,

    primary key (package_id, kind, expires_at),
    constraint a_package_notice_is_sent_or_given_up_not_both check (sent_at is null or gave_up_at is null)
);

commit;
