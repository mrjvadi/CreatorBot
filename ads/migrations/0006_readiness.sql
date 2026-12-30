-- 0006: member-bot readiness — a campaign is placed only where the member-bot
-- can count its joins.
--
-- The member-bot sees a channel's members only while it is an administrator
-- there. A campaign whose chat has no pool bot as admin can never be counted,
-- so it must not sit on any bot's seat nor spend a budget. The state comes from
-- the member service; every existing row starts 'unchecked' (treated as not
-- covered) until the first answer, so nothing is placed on a guess.
--
-- Expand-only: one new column with a default, nothing dropped or rewritten.

alter table campaigns
    add column readiness    text not null default 'unchecked'
        check (readiness in ('unchecked', 'covered', 'needs_member_bot')),
    add column readiness_at timestamptz;
