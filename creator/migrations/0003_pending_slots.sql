-- 0003_pending_slots.sql — a purchase being provisioned occupies a slot.
--
-- fleet_utilisation() in 0001 counted only instance rows. But the instance row
-- is written when a purchase completes, and between asking a server for a
-- container and the answer coming back that server is doing the work. The Go
-- side (store.Servers) was corrected to count both; this brings the SQL view an
-- operator reads into agreement with it, so the two never give different
-- answers to "how full is the fleet".

begin;

create or replace function fleet_utilisation(max_silence interval)
returns table (used bigint, capacity bigint)
language sql stable as $$
    select coalesce(sum(live.used), 0)::bigint + coalesce(sum(pending.used), 0)::bigint,
           coalesce(sum(s.capacity), 0)::bigint
      from servers s
      left join lateral (
          select count(*) as used
            from instances i
           where i.server_id = s.id and i.desired <> 'removed'
      ) live on true
      left join lateral (
          select count(*) as used
            from purchases p
           where p.server_id = s.id and p.state = 'provisioning'
      ) pending on true
     where not s.draining
       and s.last_seen is not null
       and now() - s.last_seen <= max_silence
$$;

commit;
