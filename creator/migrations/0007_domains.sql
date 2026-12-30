-- 0007: the hosts an instance answers on (edge DESIGN §5-§9).
--
-- Every instance with a public surface has one default host,
-- <slug>.<BOTS_DOMAIN>, minted when its purchase completes, and may carry the
-- customer's own custom hosts, each proved by a TXT record and pointed at the
-- edge by a CNAME or A record. Exactly one of them is canonical: the host the
-- product builds its links from (PRODUCT_PUBLIC_URL).
--
-- Additive: nothing here changes a column or constraint that exists, so a
-- creator that predates it keeps working against the migrated database.

begin;

-- ── instances ──────────────────────────────────────────────────────────────
alter table instances
    -- Where the public surface listens, as the agent reported it
    -- (PRODUCT_PUBLIC_ADDR as the edge reaches it). Internal network only,
    -- like admin_url; empty for a product with no public surface.
    add column public_upstream text not null default '',

    -- "The agent has not yet been told the canonical host". Every change of
    -- canonical host bumps reconfigure_seq inside the transaction that changes
    -- it; the agent accepting the reconfigure sets reconfigure_acked to the
    -- sequence it was sent. seq > acked is the durable marker a crash cannot
    -- lose, and the sequence is part of the command's idempotency key.
    add column reconfigure_seq   int not null default 0 check (reconfigure_seq >= 0),
    add column reconfigure_acked int not null default 0 check (reconfigure_acked >= 0);

alter table instances add constraint reconfigure_never_acks_the_future
    check (reconfigure_acked <= reconfigure_seq);

-- ── instance_domains ───────────────────────────────────────────────────────
--
-- Why a surrogate key and a partial unique index on host, rather than host as
-- the primary key: a removed domain is kept (the console shows the history, and
-- an operator can see who held a host), yet the same host must be addable again
-- later, by anyone. A primary key on host would forbid that; moving removed
-- rows to a history table would split one fact over two tables and make
-- "removed" a copy-and-delete that a crash can leave half done. The partial
-- index says exactly the invariant: among rows that are not removed, a host
-- belongs to one instance and appears once.
create table instance_domains (
    id          bigint generated always as identity primary key,

    -- Lowercase, no trailing dot, no wildcard: creator normalises before
    -- inserting and the schema refuses anything else.
    host        text not null
                check (host = lower(host) and host <> '' and length(host) <= 253
                       and host !~ '[[:space:]*/:@]' and host !~ '\.$' and position('.' in host) > 0),
    instance_id text not null references instances(id),
    kind        text not null check (kind in ('default', 'custom')),
    state       text not null check (state in ('pending', 'verified', 'active', 'dangling', 'removed')),

    -- pv1-<26 base32>: what the customer publishes at _platform-verify.<host>.
    -- Not a secret (it ends up in public DNS); empty on a default host.
    txt_value   text not null default '',

    -- The host the instance's public URL is built from.
    canonical   boolean not null default false,

    -- Why the last check failed: "<reason code>: <detail>", or empty.
    failure     text not null default '',

    checked_at     timestamptz,   -- last attempt, conclusive or not
    confirmed_at   timestamptz,   -- last time DNS was conclusively right for the state
    verified_at    timestamptz,   -- when the TXT was first seen
    activated_at   timestamptz,   -- when it last became active (orders canonical)
    dangling_since timestamptz,

    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now(),

    -- A default host is born active and proves nothing: it is ours.
    constraint default_hosts_are_active_and_unproved
        check (kind <> 'default' or (state = 'active' and txt_value = '')),
    -- A custom host carries the token the customer must publish.
    constraint custom_hosts_carry_a_token
        check (kind <> 'custom' or txt_value <> ''),
    -- Only a host that is being served can be the canonical one.
    constraint only_active_hosts_are_canonical
        check (not canonical or state = 'active'),
    -- dangling_since is exactly the mark of the dangling state.
    constraint dangling_says_since
        check ((state = 'dangling') = (dangling_since is not null))
);

create trigger instance_domains_touch_updated_at
    before update on instance_domains
    for each row execute function touch_updated_at();

-- A host belongs to one instance, once, while it is not removed. Across ALL
-- instances: this is the anti-takeover rule.
create unique index instance_domains_host_live
    on instance_domains (host) where state <> 'removed';

-- At most one canonical host per instance, and at most one default.
create unique index instance_domains_one_canonical
    on instance_domains (instance_id) where canonical;
create unique index instance_domains_one_default
    on instance_domains (instance_id) where kind = 'default';

create index instance_domains_by_instance on instance_domains (instance_id);

-- The recheck loop's input: custom domains still alive, least recently tried
-- first.
create index instance_domains_due
    on instance_domains (checked_at nulls first)
    where kind = 'custom' and state <> 'removed';

commit;
