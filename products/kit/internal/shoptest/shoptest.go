// Package shoptest is a throwaway shop database for the discount and referral
// tests: the tables a product keeps, under the same row-level security.
package shoptest

import (
	"context"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
)

// Instance is the SQL expression a Config names.
const Instance = "shoptest_current_instance()"

const schema = `
do $$ begin if not exists (select 1 from pg_roles where rolname = 'shoptest_app') then create role shoptest_app nologin; end if; end $$;
create or replace function shoptest_current_instance() returns text language sql stable as $$ select nullif(current_setting('shoptest.instance', true), '') $$;
create table users (instance_id text not null default shoptest_current_instance(), telegram_id bigint not null,
    name text not null default '', invited_by bigint check (invited_by <> telegram_id), primary key (instance_id, telegram_id));
create table settings (instance_id text not null default shoptest_current_instance(), key text not null, value text not null,
    primary key (instance_id, key));
create table wallet_balances (instance_id text not null default shoptest_current_instance(), telegram_id bigint not null,
    currency text not null, balance bigint not null default 0 check (balance >= 0), updated_at timestamptz not null default now(),
    primary key (instance_id, telegram_id, currency));
create table wallet_ledger (instance_id text not null default shoptest_current_instance(), id bigint generated always as identity,
    telegram_id bigint not null, currency text not null, delta bigint not null check (delta <> 0),
    balance_after bigint not null check (balance_after >= 0), reason text not null, payment_id bigint, ref text not null default '',
    actor bigint, note text not null default '', created_at timestamptz not null default now(), primary key (instance_id, id));
create table discount_codes (instance_id text not null default shoptest_current_instance(), id integer generated always as identity,
    code text not null, percent integer, amount_minor bigint, currency text not null default '', max_uses integer not null default 0,
    per_user integer not null default 1, min_order_minor bigint not null default 0, expires_at timestamptz,
    enabled boolean not null default true, created_at timestamptz not null default now(),
    primary key (instance_id, id), unique (instance_id, code));
create table discount_uses (instance_id text not null default shoptest_current_instance(), order_id bigint not null,
    code_id integer not null, user_id bigint not null, created_at timestamptz not null default now(), released_at timestamptz,
    primary key (instance_id, order_id), foreign key (instance_id, code_id) references discount_codes (instance_id, id));
create table discount_selections (instance_id text not null default shoptest_current_instance(), user_id bigint not null,
    target text not null, code_id integer not null, created_at timestamptz not null default now(),
    primary key (instance_id, user_id, target));
create table code_tries (instance_id text not null default shoptest_current_instance(), id bigint generated always as identity,
    user_id bigint not null, at timestamptz not null, primary key (instance_id, id));
create table referral_rewards (instance_id text not null default shoptest_current_instance(), order_id bigint not null,
    inviter_id bigint not null, invitee_id bigint not null, amount_minor bigint not null check (amount_minor > 0),
    currency text not null, created_at timestamptz not null default now(), reversed_at timestamptz,
    reversed_minor bigint not null default 0, primary key (instance_id, order_id));
do $$ declare t text; begin
  foreach t in array array['users','settings','wallet_balances','wallet_ledger','discount_codes','discount_uses',
    'discount_selections','code_tries','referral_rewards'] loop
    execute format('alter table %I enable row level security', t);
    execute format('alter table %I force row level security', t);
    execute format('create policy %I on %I using (instance_id = shoptest_current_instance()) with check (instance_id = shoptest_current_instance())', t || '_t', t);
    execute format('grant select, insert, update, delete on %I to shoptest_app', t);
  end loop; end $$;
grant usage on all sequences in schema public to shoptest_app;
`

// New makes a database and returns a way to open a pool as one instance of it.
func New(t *testing.T) func(instance string) *pgxpool.Pool {
	t.Helper()
	db := testdb.New(t, testdb.Spec{Product: "shoptest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "shoptest_app",
		FS: fstest.MapFS{"0001_shop.sql": {Data: []byte(schema)}}})
	return func(instance string) *pgxpool.Pool {
		t.Helper()
		pool, err := pgstore.Open(context.Background(), db.AppDSN, pgstore.Tenant{
			Setting: "shoptest.instance", IdentityFunc: Instance, ID: instance, MaxConns: 24})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		return pool
	}
}

// Tx runs f in one transaction, committed only if f returns nil.
func Tx(ctx context.Context, pool *pgxpool.Pool, f func(pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
