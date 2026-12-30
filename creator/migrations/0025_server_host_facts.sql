-- 0025: host facts reported by agentd, and the operator's number as the limit.
--
-- Expand-only. The new columns are nullable: NULL means "the agent did not
-- say" (an older agent, or a heartbeat that predates this migration), which
-- the panel shows as unknown rather than guessing.
--
-- fleet_utilisation changes meaning in one place: a server's capacity is the
-- operator's override when one is set, else the agent's reported capacity. The
-- agent's CAPACITY is now a technical ceiling the agent enforces itself (it
-- refuses a provision past it); creator no longer clamps the operator's
-- number to it, which made a manual number above the agent's env useless.

ALTER TABLE servers
    ADD COLUMN mem_total_mb     bigint,
    ADD COLUMN mem_available_mb bigint,
    ADD COLUMN cpu_count        integer,
    ADD COLUMN load1            double precision,
    ADD COLUMN load5            double precision,
    ADD COLUMN host_seen_at     timestamptz;

CREATE OR REPLACE FUNCTION fleet_utilisation(max_silence interval)
RETURNS TABLE (used bigint, capacity bigint)
LANGUAGE sql STABLE AS $$
    SELECT coalesce(sum(live.used), 0)::bigint + coalesce(sum(pending.used), 0)::bigint,
           coalesce(sum(coalesce(s.capacity_override, s.capacity)), 0)::bigint
    FROM servers s
    LEFT JOIN LATERAL (
        SELECT count(*) AS used FROM instances i
        WHERE i.server_id = s.id AND i.desired <> 'removed'
    ) live ON true
    LEFT JOIN LATERAL (
        SELECT count(*) AS used FROM purchases p
        WHERE p.server_id = s.id AND p.state = 'provisioning'
    ) pending ON true
    WHERE NOT s.draining AND NOT s.placement_paused AND s.placement_role <> 'backup'
      AND s.last_seen IS NOT NULL AND now() - s.last_seen <= max_silence
$$;
