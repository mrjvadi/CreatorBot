-- 0011: reports by id, and a campaign's own caps.
--
-- report_runs gives every campaign, and every campaign on one bot or publisher
-- chat, a short id that opens its report. The figures are not kept here: they
-- are read from the rows money is paid from.
--
-- Caps are all off (0 / null) until someone sets one. They are applied where
-- joins and views are written, in the database, so that every path obeys them
-- and two joins at once cannot both take the last place. The first cap reached
-- ends the campaign once: it is shown no more and nothing new is counted. Its
-- state and budget are left alone, so time already counted goes on being paid.
-- The member cap is hard: whoever was counted first keeps the place.
--
-- A campaign ended by a cap can be started again (a channel has one campaign
-- only). That opens a new run: the closed run keeps its limits and times in
-- campaign_periods and its own report ids; people, viewers and caps of the new
-- run count from run_from. Payment does not change: it stays per person per
-- chat over the campaign's life.
--
-- A post keeps what was sent: editing a campaign later does not change it.
--
-- Expand-only: new columns with defaults, a new table and new triggers.

begin;

alter table campaigns
    add column max_members  int not null default 0 check (max_members >= 0),
    add column max_viewers  int not null default 0 check (max_viewers >= 0),
    add column start_at     timestamptz,
    add column end_at       timestamptz,
    add column ended_at     timestamptz,
    add column ended_reason text not null default '',
    add column ended_told     boolean not null default false, -- the advertiser heard of it
    add column ended_claim_at timestamptz,                    -- a send of that notice is under way
    add column run_no         int not null default 1,
    add column run_from       timestamptz;                    -- null is the campaign's start

-- The closed runs of a campaign, with the limits they had.
create table campaign_periods (
    campaign_id  bigint      not null references campaigns(id),
    no           int         not null,
    started_at   timestamptz,
    ended_at     timestamptz not null,
    ended_reason text        not null,
    max_members  int         not null,
    max_viewers  int         not null,
    start_at     timestamptz,
    end_at       timestamptz,
    closed_at    timestamptz not null, -- the next run starts here
    primary key (campaign_id, no)
);
create trigger campaign_periods_no_delete before delete on campaign_periods for each row execute function detail_rows_kept();

-- Who was shown a join campaign's button in a later run (the first run's
-- viewers are its memberships).
create table run_sightings (
    campaign_id bigint      not null references campaigns(id),
    run_no      int         not null,
    user_id     bigint      not null,
    instance    text        not null,
    at          timestamptz not null,
    primary key (campaign_id, run_no, user_id, instance)
);
create trigger run_sightings_no_delete before delete on run_sightings for each row execute function detail_rows_kept();

alter table settings add column report_hidden text[] not null default '{}';

create table report_runs (
    id          text        primary key check (id ~ '^[0-9A-Z]{8}$'),
    campaign_id bigint      not null references campaigns(id),
    instance    text        not null default '', -- '' is the whole campaign
    run_no      int         not null default 1,
    shared      boolean     not null default false,
    created_at  timestamptz not null default now(),
    unique (campaign_id, instance, run_no)
);
create trigger report_runs_no_delete before delete on report_runs for each row execute function detail_rows_kept();

alter table publisher_posts
    add column snapshot jsonb,
    add column lost_at  timestamptz; -- the posting bot lost the chat while the post was up

create function keep_post_snapshot() returns trigger language plpgsql as $$
begin
    if new.state = 'posted' and new.snapshot is null then
        select creative into new.snapshot from campaigns where id = new.campaign_id;
    end if;
    return new;
end $$;
create trigger publisher_posts_snapshot before insert or update on publisher_posts
    for each row execute function keep_post_snapshot();

-- What was up when the posting bot lost a chat is only known until then.
create function post_lost() returns trigger language plpgsql as $$
begin
    update publisher_posts set lost_at = coalesce(new.last_seen, now())
     where chat_id = new.chat_id and state = 'posted' and lost_at is null;
    return null;
end $$;
create trigger publisher_chats_lost after update of can_post on publisher_chats
    for each row when (old.can_post and not new.can_post) execute function post_lost();

-- One person of one chat is looked up on every join and every counted row.
create index memberships_by_person on memberships (chat_id, user_id);

-- People counted in a chat whose join is in [from_at, upto); null is open.
create function run_members(chat bigint, from_at timestamptz, upto timestamptz) returns bigint language sql volatile as $$
    select count(distinct user_id) from memberships
     where chat_id = chat and joined_at is not null and void_reason = ''
       and (from_at is null or joined_at >= from_at) and (upto is null or joined_at < upto)
$$;

-- Ends the chat's current run when it is full, with the latest join it counted.
create function end_full_run(chat bigint) returns void language sql volatile as $$
    update campaigns c set ended_reason = 'members', ended_at = (
            select max(joined_at) from memberships
             where chat_id = chat and void_reason = '' and (c.run_from is null or joined_at >= c.run_from))
     where c.chat_id = chat and c.kind = 'join' and c.max_members > 0 and c.ended_at is null
       and run_members(chat, c.run_from, null) >= c.max_members
$$;

-- The BEFORE triggers only refuse (they also run for a row that ON CONFLICT then
-- turns into an update); ending is done AFTER, for rows really written. Both
-- lock the campaign row, so two joins cannot take the last place. A row takes a
-- place when it becomes counted: a new join, or a void one counted again.
--
-- A restore after a gap counts many rows again in one transaction. It sets
-- ads.restore_count to the current run's count, which is then kept up row by row
-- instead of being counted for each, and ends the run itself when done.
create function cap_join() returns trigger language plpgsql as $$
declare
    c    campaigns%rowtype;
    p    campaign_periods%rowtype;
    upto timestamptz;
    kept bigint := nullif(current_setting('ads.restore_count', true), '')::bigint;
    used bigint;
begin
    if new.joined_at is null or new.void_reason <> ''
       or (tg_op = 'UPDATE' and old.joined_at is not null and old.void_reason = '') then
        return new;
    end if;
    select * into c from campaigns
     where chat_id = new.chat_id and kind = 'join'
       and (max_members > 0 or start_at is not null or end_at is not null or ended_at is not null or run_no > 1)
       for update;
    -- someone already counted here stays one person
    if not found or exists (select 1 from memberships where chat_id = new.chat_id and user_id = new.user_id
                                                       and joined_at is not null and void_reason = '') then
        return new;
    end if;
    -- a join of a closed run heard of late is judged by that run's limits
    if new.joined_at < c.run_from then
        select * into p from campaign_periods where campaign_id = c.id and closed_at > new.joined_at order by no limit 1;
        c.run_from := p.started_at;
        c.start_at := p.start_at;
        c.end_at := p.end_at;
        c.ended_at := p.ended_at;
        c.max_members := p.max_members;
        upto := p.closed_at;
        kept := null;
    end if;
    if c.max_members > 0 then
        used := coalesce(kept, run_members(new.chat_id, c.run_from, upto));
    end if;
    if new.joined_at < c.start_at then
        new.void_reason := 'before_start';
    elsif new.joined_at >= c.end_at
          -- a full run takes nobody; a run ended by time or viewers takes who joined before
          or new.joined_at > c.ended_at
          or used >= c.max_members then
        new.void_reason := 'after_end';
    elsif kept is not null then
        perform set_config('ads.restore_count', (kept + 1)::text, true);
    end if;
    return new;
end $$;
create trigger memberships_cap before insert or update on memberships
    for each row execute function cap_join();

create function cap_join_end() returns trigger language plpgsql as $$
begin
    if new.joined_at is null or new.void_reason <> ''
       or (tg_op = 'UPDATE' and old.joined_at is not null and old.void_reason = '')
       or coalesce(current_setting('ads.restore_count', true), '') <> '' then
        return null;
    end if;
    perform end_full_run(new.chat_id);
    return null;
end $$;
create trigger memberships_cap_end after insert or update on memberships
    for each row execute function cap_join_end();

-- A join campaign's viewers are the people a bot showed the button to: its
-- memberships in the first run, its sightings in a later one.
create function run_join_viewers(campaign bigint, chat bigint, run int) returns bigint language sql volatile as $$
    select case when run = 1
        then (select count(distinct user_id) from memberships where chat_id = chat)
        else (select count(distinct user_id) from run_sightings where campaign_id = campaign and run_no = run) end
$$;

create function cap_sighting_end() returns trigger language plpgsql as $$
begin
    perform 1 from campaigns where chat_id = new.chat_id and kind = 'join' and run_no = 1 and max_viewers > 0 and ended_at is null for update;
    if found then
        update campaigns c set ended_at = new.first_seen, ended_reason = 'viewers'
         where c.chat_id = new.chat_id and c.kind = 'join' and c.ended_at is null
           and run_join_viewers(c.id, c.chat_id, 1) >= c.max_viewers;
    end if;
    return null;
end $$;
create trigger memberships_viewers after insert on memberships
    for each row execute function cap_sighting_end();

-- Every sighting tries to insert, also of a person already known, so this runs
-- BEFORE the insert's conflict rule. A leave is not a sighting.
create function run_sighting() returns trigger language plpgsql as $$
declare
    c campaigns%rowtype;
begin
    if new.joined_at is null and new.left_at is not null then
        return new;
    end if;
    select * into c from campaigns
     where chat_id = new.chat_id and kind = 'join' and run_no > 1 and ended_at is null and new.first_seen >= run_from;
    if not found then
        return new;
    end if;
    if c.max_viewers > 0 then
        perform 1 from campaigns where id = c.id for update;
    end if;
    insert into run_sightings (campaign_id, run_no, user_id, instance, at)
    values (c.id, c.run_no, new.user_id, new.instance, new.first_seen) on conflict do nothing;
    if c.max_viewers > 0 then
        update campaigns set ended_at = new.first_seen, ended_reason = 'viewers'
         where id = c.id and ended_at is null and run_join_viewers(c.id, c.chat_id, c.run_no) >= c.max_viewers;
    end if;
    return new;
end $$;
create trigger memberships_sighting before insert on memberships
    for each row execute function run_sighting();

-- A view campaign's view after its end is not recorded, so never paid.
create function run_views(campaign bigint, from_at timestamptz) returns bigint language sql volatile as $$
    select count(*) from views where campaign_id = campaign and not flagged and (from_at is null or at >= from_at)
$$;

create function cap_view() returns trigger language plpgsql as $$
declare
    c campaigns%rowtype;
begin
    select * into c from campaigns
     where id = new.campaign_id
       and (max_viewers > 0 or start_at is not null or end_at is not null or ended_at is not null or run_no > 1)
       for update;
    -- a repeat of a recorded view is for the insert's own conflict rule
    if not found or exists (select 1 from views where campaign_id = new.campaign_id and user_id = new.user_id) then
        return new;
    end if;
    if new.at < c.run_from or new.at < c.start_at or new.at >= c.end_at or new.at > c.ended_at
       or (c.max_viewers > 0 and run_views(c.id, c.run_from) >= c.max_viewers) then
        return null;
    end if;
    return new;
end $$;
create trigger views_cap before insert on views for each row execute function cap_view();

create function cap_view_end() returns trigger language plpgsql as $$
begin
    update campaigns c set ended_at = new.at, ended_reason = 'viewers'
     where c.id = new.campaign_id and c.max_viewers > 0 and c.ended_at is null
       and run_views(c.id, c.run_from) >= c.max_viewers;
    return null;
end $$;
create trigger views_cap_end after insert or update on views for each row execute function cap_view_end();

commit;
