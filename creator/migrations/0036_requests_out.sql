-- 0036: bots' requests to customers' panels leave through the edges
-- (edge/SPEC-FLEET.md, "Requests out").
--
-- Additive: new columns with defaults and one new table, so the creator before
-- it keeps working against the migrated database.

begin;

alter table edge_settings add column requests_out_on boolean not null default false;

-- What panels see, when the server leaves from another address than the one
-- it is reached on.
alter table edge_servers add column egress_ip text not null default '';

-- The mark of the egress the agent last reported for the container; empty
-- means it connects directly.
alter table instances add column egress text not null default '';

-- Which edge an instance's requests leave from. A row stays until the
-- instance is known to connect directly again.
create table instance_edges (
    -- No reference to instances: a new bot is tied before its row exists.
    instance_id  text        primary key,
    -- Null while no edge can take it: its requests are refused meanwhile.
    edge_id      text        references edge_servers(id),
    -- The owner's choice to keep this address while the edge is silent.
    stay         boolean     not null default false,
    -- The address the owner was last told to allow on their panel.
    told_address text        not null default '',
    assigned_at  timestamptz not null default now()
);

create index instance_edges_edge on instance_edges (edge_id);

commit;
