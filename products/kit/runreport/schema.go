package runreport

// Schema is the SQL of the four tables, with %[1]s for the product's function
// that returns the current instance and %[2]s for its app role. A product
// copies the result into a numbered migration.
const Schema = `
create table report_runs (
    instance_id  text not null default %[1]s,
    id           text not null,
    subject      text not null,
    label        text not null default '',
    detail       text not null default '',
    started_at   timestamptz not null default now(),
    counted_from timestamptz not null default now(),
    ended_at     timestamptz,
    end_reason   text not null default '',
    max_members  integer not null default 0 check (max_members >= 0),
    max_viewers  integer not null default 0 check (max_viewers >= 0),
    start_at     timestamptz,
    end_at       timestamptz,
    viewers      integer not null default 0,
    shows        bigint not null default 0,
    members      integer not null default 0,
    shared       boolean not null default false,
    last_ok_at   timestamptz not null default now(),
    primary key (instance_id, id)
);
create unique index report_runs_live on report_runs (instance_id, subject) where ended_at is null;
create index report_runs_list on report_runs (instance_id, started_at desc, id);
create table report_viewers (
    instance_id text not null default %[1]s,
    run_id      text not null,
    user_id     bigint not null,
    first_at    timestamptz not null,
    last_at     timestamptz not null,
    shows       integer not null default 1,
    was_out     boolean not null default false,
    primary key (instance_id, run_id, user_id)
);
create table report_members (
    instance_id text not null default %[1]s,
    id          bigint generated always as identity,
    run_id      text not null,
    user_id     bigint not null,
    joined_at   timestamptz not null,
    source      text not null,
    left_at     timestamptz,
    left_approx boolean not null default false,
    left_in_gap boolean not null default false,
    primary key (instance_id, id)
);
create unique index report_members_in on report_members (instance_id, run_id, user_id) where left_at is null;
create index report_members_user on report_members (instance_id, run_id, user_id);
create index report_members_time on report_members (instance_id, run_id, joined_at, id);
create table report_gaps (
    instance_id text not null default %[1]s,
    id          bigint generated always as identity,
    run_id      text not null,
    valid_until timestamptz not null,
    found_at    timestamptz not null,
    by_user     bigint not null default 0,
    returned_at timestamptz,
    closed_at   timestamptz,
    phase       smallint not null default 1,
    cursor_id   bigint not null default 0,
    total       integer not null default 0,
    done        integer not null default 0,
    primary key (instance_id, id)
);
create unique index report_gaps_open on report_gaps (instance_id, run_id) where closed_at is null;

do $$
declare t text;
begin
    foreach t in array array['report_runs','report_viewers','report_members','report_gaps'] loop
        execute format('alter table %%I enable row level security', t);
        execute format('alter table %%I force row level security', t);
        execute format('create policy %%I on %%I using (instance_id = %[1]s) with check (instance_id = %[1]s)', t || '_tenant', t);
        -- The history is never deleted: the application has no right to.
        execute format('revoke all on %%I from %[2]s', t);
        execute format('grant select, insert, update on %%I to %[2]s', t);
    end loop;
end $$;
`

// SchemaLoss is the second step, after Schema: what is needed to say that
// events were lost. It takes the same two names (and uses neither).
const SchemaLoss = `
alter table report_runs add column lost integer not null default 0;
alter table report_runs add column lost_at timestamptz;
alter table report_gaps add column by_loss boolean not null default false;
`
