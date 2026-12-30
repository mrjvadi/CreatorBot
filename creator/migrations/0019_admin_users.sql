begin;

create table operator_user_credits (
    key text primary key,
    operator_id text not null,
    user_id text not null,
    minor bigint not null check (minor > 0),
    reason text not null,
    source text not null,
    requested_at timestamptz not null default now(),
    credited_at timestamptz
);

create table operator_panel_grants (
    id bigint generated always as identity primary key,
    operator_id text not null,
    session_digest text not null,
    user_id text not null,
    instance_id text not null,
    reason text not null,
    granted_at timestamptz not null default now(),
    expires_at timestamptz not null
);

create index operator_panel_grants_lookup
    on operator_panel_grants (operator_id, session_digest, instance_id, user_id, expires_at desc);

commit;
