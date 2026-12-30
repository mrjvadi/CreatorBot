ALTER TABLE servers
    ADD COLUMN capacity_override integer CHECK (capacity_override >= 0),
    ADD COLUMN placement_role text NOT NULL DEFAULT 'general'
        CHECK (placement_role IN ('general', 'free', 'paid', 'backup'));

ALTER TABLE server_placement_audit
    ADD COLUMN capacity_override integer,
    ADD COLUMN placement_role text NOT NULL DEFAULT 'general';

CREATE OR REPLACE FUNCTION fleet_utilisation(max_silence interval)
RETURNS TABLE (used bigint, capacity bigint)
LANGUAGE sql STABLE AS $$
    SELECT coalesce(sum(live.used), 0)::bigint + coalesce(sum(pending.used), 0)::bigint,
           coalesce(sum(least(s.capacity, coalesce(s.capacity_override, s.capacity))), 0)::bigint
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
