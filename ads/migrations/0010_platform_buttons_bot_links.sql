-- 0010: which bots carry the platform's buttons, and join links that only the
-- member-bot makes.
--
-- platform_buttons starts at 'free', which is how seats were given before it
-- existed: applying this changes nothing there.
--
-- A join campaign has no link of its own any more. Every bot that shows it
-- gets its own named link (campaign_links), and a join is counted only when
-- the member-bot sees it through that link. legacy_url keeps the link an
-- existing campaign already had: a bot goes on showing it until that bot's
-- own link is made. New campaigns have none and are shown only once linked.
-- join_url stays for the released version, which still reads it.
--
-- One live link per (campaign, instance). A link that stopped working is
-- dropped, never deleted: a late report through it must still find its bot.
--
-- Every stay is also written down by itself (membership_stays), for the detail
-- reports: a trigger on memberships keeps it, so it cannot disagree with the
-- rows money is computed from, whichever version writes them. A time seen by
-- the member-bot in Telegram is exact; one learned from a later check is not.
-- The time a member is paid for is the sum of these stays (counted_stays
-- below), so time away is not paid. Memberships that existed before this have
-- one stay from their first join, so an absence before today is unknown and
-- stays counted, as it was.
--
-- Stays are never deleted. A stay that counts for nothing (the chat could not
-- be seen, or the join was judged fake) is marked with the reason, and one
-- counted again after a re-check is a row of its own.
--
-- Expand-only: new columns with defaults and a new table; the join_url check
-- is only widened, to allow a campaign that was made without a link.

begin;

alter table settings
    add column platform_buttons text not null default 'free' check (platform_buttons in ('free', 'all', 'off'));

alter table campaigns add column legacy_url text not null default '';
update campaigns set legacy_url = join_url where kind = 'join' and join_url <> '';

alter table campaigns drop constraint campaigns_join_url_check;
alter table campaigns add constraint campaigns_join_url_check
    check (join_url = '' or join_url like 'https://t.me/%' or join_url like 'tg://%');

create table campaign_links (
    id            bigint generated always as identity primary key,
    campaign_id   bigint      not null references campaigns(id),
    instance      text        not null check (instance <> ''),
    chat_id       bigint      not null,
    kind          text        not null check (kind in ('owned', 'granted')),
    url           text        not null default '',
    bot           text        not null default '', -- the pool bot that made it
    error         text        not null default '',
    attempts      int         not null default 0,
    retry_at      timestamptz not null,
    made_at       timestamptz,
    used_at       timestamptz not null,            -- last time the bot asked and was to show it
    missing_since timestamptz,                     -- its maker is not reported in the chat
    dropped_at    timestamptz,                     -- no longer shown
    revoked_at    timestamptz,                     -- taken back in Telegram, or nothing to take back
    created_at    timestamptz not null default now()
);
create unique index campaign_links_one_live on campaign_links (campaign_id, instance) where dropped_at is null;
create index campaign_links_to_make on campaign_links (retry_at) where dropped_at is null and url = '';
create index campaign_links_to_revoke on campaign_links (retry_at) where dropped_at is not null and revoked_at is null;

alter table memberships
    add column join_exact boolean not null default false,
    add column left_exact boolean not null default false;

create table membership_stays (
    id         bigint generated always as identity primary key,
    instance   text        not null,
    chat_id    bigint      not null,
    user_id    bigint      not null,
    link       text        not null default '', -- the invite link's name, "" when not by a link
    joined_at  timestamptz not null,
    join_exact boolean     not null default false,
    left_at     timestamptz,
    left_exact  boolean     not null default false,
    void_reason text        not null default '' -- why it counts for nothing
);
create index membership_stays_by_member on membership_stays (chat_id, user_id, instance);
create index membership_stays_by_time on membership_stays (chat_id, joined_at);
create index membership_stays_by_bot on membership_stays (instance, joined_at);

insert into membership_stays (instance, chat_id, user_id, link, joined_at, left_at, void_reason)
select instance, chat_id, user_id, coalesce(link, ''), joined_at, left_at, void_reason from memberships where joined_at is not null;

create function membership_stay() returns trigger language plpgsql as $$
declare
    was_in boolean := tg_op = 'UPDATE' and old.joined_at is not null;
    opened timestamptz;
begin
    if new.joined_at is null then
        return null;
    end if;
    if not was_in then
        insert into membership_stays (instance, chat_id, user_id, link, joined_at, join_exact, left_at, left_exact, void_reason)
        values (new.instance, new.chat_id, new.user_id, coalesce(new.link, ''), new.joined_at, new.join_exact, new.left_at, new.left_exact, new.void_reason);
        return null;
    end if;
    if old.void_reason <> '' and new.void_reason = '' and new.joined_at is distinct from old.joined_at then
        -- counted again: the void stay is closed where the new one starts
        update membership_stays set left_at = coalesce(left_at, new.joined_at)
         where chat_id = new.chat_id and user_id = new.user_id and instance = new.instance and left_at is null;
        insert into membership_stays (instance, chat_id, user_id, link, joined_at, join_exact, left_at, left_exact)
        values (new.instance, new.chat_id, new.user_id, coalesce(new.link, ''), new.joined_at, new.join_exact, new.left_at, new.left_exact);
        return null;
    end if;
    if old.left_at is null and new.left_at is not null then
        update membership_stays set left_at = new.left_at, left_exact = new.left_exact
         where chat_id = new.chat_id and user_id = new.user_id and instance = new.instance and left_at is null;
    elsif old.left_at is not null and new.left_at is null then
        opened := coalesce(new.last_seen, old.left_at);
        insert into membership_stays (instance, chat_id, user_id, link, joined_at, join_exact, void_reason)
        values (new.instance, new.chat_id, new.user_id, coalesce(new.link, ''), opened, new.join_exact, new.void_reason);
    elsif old.left_at is distinct from new.left_at then
        -- the leave of an ended stay was dated again
        update membership_stays set left_at = new.left_at, left_exact = new.left_exact
         where chat_id = new.chat_id and user_id = new.user_id and instance = new.instance and left_at = old.left_at;
    end if;
    -- An outage mark is taken off only within the bounds of the gap that moved.
    if old.void_reason is distinct from new.void_reason and old.void_reason <> 'outage' then
        update membership_stays set void_reason = new.void_reason
         where chat_id = new.chat_id and user_id = new.user_id and instance = new.instance and void_reason = old.void_reason;
    end if;
    return null;
end $$;
create trigger memberships_stays after insert or update on memberships for each row execute function membership_stay();

create function detail_rows_kept() returns trigger language plpgsql as $$
begin
    raise exception 'rows of % are never deleted', tg_table_name;
end $$;
create trigger membership_stays_no_delete before delete on membership_stays for each row execute function detail_rows_kept();

-- Detail and money rows go with nothing: a campaign or a settlement that has
-- them cannot be removed (they are archived by state, never deleted).
alter table funds drop constraint funds_campaign_id_fkey;
alter table funds add constraint funds_campaign_id_fkey foreign key (campaign_id) references campaigns(id);
alter table settlement_spend drop constraint settlement_spend_settlement_id_fkey;
alter table settlement_spend add constraint settlement_spend_settlement_id_fkey foreign key (settlement_id) references settlements(id);
alter table views drop constraint views_campaign_id_fkey;
alter table views add constraint views_campaign_id_fkey foreign key (campaign_id) references campaigns(id);
alter table view_payouts drop constraint view_payouts_campaign_id_fkey;
alter table view_payouts add constraint view_payouts_campaign_id_fkey foreign key (campaign_id) references campaigns(id);
alter table publisher_links drop constraint publisher_links_campaign_id_fkey;
alter table publisher_links add constraint publisher_links_campaign_id_fkey foreign key (campaign_id) references campaigns(id);
alter table publisher_posts drop constraint publisher_posts_campaign_id_fkey;
alter table publisher_posts add constraint publisher_posts_campaign_id_fkey foreign key (campaign_id) references campaigns(id);

-- When the member-bot is out of a chat, joins and stays count only up to the
-- last moment it is known to have been in (valid_until). The gap ends when a
-- bot is back, and each person counted before is checked again; until then
-- their time stays stopped. Gaps are kept for the reports, never deleted.
alter table campaigns add column covered_seen_at timestamptz;

create table coverage_gaps (
    id           bigint generated always as identity primary key,
    chat_id      bigint      not null,
    valid_until  timestamptz not null,
    detected_at  timestamptz not null,
    members      int         not null default 0, -- counted and inside at valid_until
    removed_by      bigint   not null default 0,  -- who took the bot out, when Telegram said
    removed_by_name text     not null default '',
    exact        boolean     not null default false, -- valid_until is the member-bot's own time of the loss
    returned_at  timestamptz,
    rechecked_at timestamptz
);
create unique index coverage_gaps_one_open on coverage_gaps (chat_id) where returned_at is null;
create index coverage_gaps_by_chat on coverage_gaps (chat_id, valid_until);
create trigger coverage_gaps_no_delete before delete on coverage_gaps for each row execute function detail_rows_kept();

-- The re-check after a return: who was inside before (was_member), and who had
-- been shown the button and was not.
create table coverage_rechecks (
    gap_id     bigint      not null references coverage_gaps(id),
    instance   text        not null,
    chat_id    bigint      not null,
    user_id    bigint      not null,
    was_member boolean     not null,
    tried_at   timestamptz,
    done_at    timestamptz,
    primary key (gap_id, instance, user_id)
);
create index coverage_rechecks_pending on coverage_rechecks (tried_at nulls first) where done_at is null;
create index coverage_rechecks_member on coverage_rechecks (chat_id, user_id, instance);

-- What each stay is worth in time at p_now: the one definition of time stayed,
-- used by the settlements and by the reports, so that they cannot disagree.
-- A void stay is nothing. From the part of a stay no member-bot could see,
-- nothing counts: for someone inside when the bot was lost, from then until
-- they are checked again (and no later than the next loss); for a stay that
-- began after, only while the bot was still away. The losses are worked out
-- in one pass for all stays, not per row, so that a settlement over about a
-- million stays takes seconds; a condition on chat_id reaches both halves.
create function counted_stays(p_now timestamptz)
returns table (id bigint, instance text, chat_id bigint, user_id bigint, link text,
               joined_at timestamptz, join_exact boolean, left_at timestamptz, left_exact boolean,
               void_reason text, seconds numeric)
language sql stable as $$
    select s.id, s.instance, s.chat_id, s.user_id, s.link, s.joined_at, s.join_exact, s.left_at, s.left_exact, s.void_reason,
           case when s.void_reason <> '' then 0 else greatest(0,
               extract(epoch from (least(s.left_at, p_now) - s.joined_at)) - coalesce(u.seconds, 0)) end
      from membership_stays s
      left join (
          select x.chat_id, x.id, sum(greatest(0, extract(epoch from (
                     least(x.left_at, p_now, coalesce(r.done_at, case when r.gap_id is null then g.returned_at end), g.lost_again)
                     - greatest(x.joined_at, g.valid_until))))) as seconds
            from (select c.id, c.chat_id, c.valid_until, c.returned_at,
                         min(c.valid_until) over (partition by c.chat_id order by c.id rows between 1 following and unbounded following) as lost_again
                    from coverage_gaps c) g
            join membership_stays x on x.chat_id = g.chat_id
            left join coverage_rechecks r on r.chat_id = x.chat_id and r.gap_id = g.id and r.instance = x.instance and r.user_id = x.user_id
                                          and r.was_member and x.joined_at <= g.valid_until
           group by x.chat_id, x.id
      ) u on u.chat_id = s.chat_id and u.id = s.id
$$;

commit;
