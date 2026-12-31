-- 0038_traffic.sql — account traffic (LAW-TRAFFIC-01).
-- One balance per customer account. A plan carries the traffic amount the
-- owner entered when adding it; buying/renewing adds it to the account.
-- There is deliberately no default amount anywhere in this migration.
begin;

alter table plans add column traffic_bytes bigint not null default 0
    check (traffic_bytes >= 0);
alter table package_plans add column traffic_bytes bigint not null default 0
    check (traffic_bytes >= 0);

create table traffic_accounts (
    user_id       text primary key check (user_id <> ''),
    granted_bytes bigint not null default 0 check (granted_bytes >= 0),
    used_bytes    bigint not null default 0 check (used_bytes >= 0),
    alert_open    boolean not null default false,
    updated_at    timestamptz not null default now()
);

-- Append-only account ledger: plan grants, purchases, admin edits, usage.
-- The id is the idempotency key of the action that caused the entry.
create table traffic_ledger (
    id            text primary key check (id <> ''),
    user_id       text not null check (user_id <> ''),
    kind          text not null check (kind in ('plan','package','purchase','admin_edit','usage')),
    instance_id   text,
    granted_delta bigint not null default 0,
    used_delta    bigint not null default 0 check (used_delta >= 0),
    reason        text not null default '',
    created_at    timestamptz not null default now()
);
create index traffic_ledger_user_idx on traffic_ledger (user_id, created_at);

create table traffic_usage (
    instance_id text primary key check (instance_id <> ''),
    user_id     text not null check (user_id <> ''),
    used_bytes  bigint not null default 0 check (used_bytes >= 0),
    download_bytes bigint not null default 0 check (download_bytes >= 0),
    upload_bytes bigint not null default 0 check (upload_bytes >= 0),
    updated_at  timestamptz not null default now()
);
create index traffic_usage_user_idx on traffic_usage (user_id, used_bytes desc);

create table traffic_reports (
    report_id   text not null check (report_id <> ''),
    instance_id text not null check (instance_id <> ''),
    user_id     text not null check (user_id <> ''),
    source      text not null check (source in ('bot','baseprog')),
    service     text not null default '',
    download_bytes bigint not null default 0 check (download_bytes >= 0),
    upload_bytes bigint not null default 0 check (upload_bytes >= 0),
    check (download_bytes + upload_bytes > 0),
    occurred_at timestamptz not null,
    created_at  timestamptz not null default now(),
    primary key (instance_id, report_id)
);

commit;
