-- 0035: the edge servers and the domain settings (edge/SPEC-FLEET.md).
--
-- Additive: new tables and a sequence only, so the creator before it keeps
-- working against the migrated database.

begin;

-- The base domain of the bots' addresses and what an edge is started with.
-- One row. creatord seeds it from the environment when it is not there; from
-- then on the operator's page is what changes it.
create table edge_settings (
    one         boolean     primary key default true check (one),
    base_domain text        not null default '' check (base_domain = lower(base_domain)),
    domains_on  boolean     not null default false,
    image       text        not null default '',
    acme_email  text        not null default '',
    -- The main server's PUBLIC tunnel key, as edged last told it.
    main_key    text        not null default '',
    updated_at  timestamptz not null default now(),
    updated_by  text        not null default ''
);

-- An edge's id is its DNS name (e1.<base>) and is never used twice.
create sequence edge_number;

create table edge_servers (
    id           text        primary key,
    name         text        not null check (name <> ''),
    place        text        not null default '',
    address      text        not null check (address <> ''),
    public_key   text        not null default '',
    tunnel_port  int         not null default 0 check (tunnel_port between 0 and 65535),
    paused       boolean     not null default false,
    draining     boolean     not null default false,
    sub_in       boolean     not null default true,
    requests_out boolean     not null default true,
    version      text        not null default '',
    rtt_ms       int         not null default 0,
    last_seen    timestamptz,
    joined_at    timestamptz,
    removed_at   timestamptz,
    created_at   timestamptz not null default now(),
    constraint joined_edges_have_a_key check (joined_at is null or (public_key <> '' and tunnel_port > 0))
);

create unique index edge_servers_name_live on edge_servers (lower(name)) where removed_at is null;
create unique index edge_servers_address_live on edge_servers (address) where removed_at is null;
create unique index edge_servers_key_live on edge_servers (public_key) where removed_at is null and public_key <> '';

create table edge_usage (
    edge_id        text   not null references edge_servers(id),
    day            date   not null,
    sub_requests   bigint not null default 0,
    sub_bytes      bigint not null default 0,
    panel_requests bigint not null default 0,
    primary key (edge_id, day)
);

commit;
