// Package paytest is a throwaway bot database for the payment tests: the
// engine's schema and the plain orders under row-level security, and helpers
// that build engines against it.
package paytest

import (
	"context"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/plain"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
)

// Instance is the SQL expression of the tests' identity.
const Instance = "paytest_current_instance"

const prelude = `
do $$ begin if not exists (select 1 from pg_roles where rolname = 'paytest_app') then create role paytest_app nologin; end if; end $$;
create or replace function paytest_current_instance() returns text language sql stable as $$ select nullif(current_setting('paytest.instance', true), '') $$;
`

// DB is a fresh database.
type DB struct {
	testdb.DB
	t testing.TB
}

// New migrates a fresh database.
func New(t testing.TB) DB {
	t.Helper()
	sql := prelude + payments.SchemaSQL(Instance, "paytest_app") + plain.SchemaSQL(Instance, "paytest_app")
	return DB{DB: testdb.New(t, testdb.Spec{Product: "paytest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "paytest_app",
		FS: fstest.MapFS{"0001_pay.sql": {Data: []byte(sql)}}}), t: t}
}

// Pool opens the database as one instance.
func (d DB) Pool(instance string) *pgxpool.Pool {
	d.t.Helper()
	pool, err := pgstore.Open(context.Background(), d.AppDSN, pgstore.Tenant{Setting: "paytest.instance",
		IdentityFunc: Instance + "()", ID: instance, MaxConns: 24})
	if err != nil {
		d.t.Fatal(err)
	}
	d.t.Cleanup(pool.Close)
	return pool
}

// Clock is a time the test moves.
type Clock struct {
	mu sync.Mutex
	at time.Time
}

// NewClock starts at noon of a fixed day, Tehran and UTC the same date.
func NewClock() *Clock { return &Clock{at: time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)} }

// Now is the clock's time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

// Add moves the clock.
func (c *Clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}
