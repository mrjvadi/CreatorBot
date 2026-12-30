package auditlog_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/mrjvadi/products/kit/auditlog"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
)

func schema(detail string) string {
	return `do $$ begin
	if not exists (select 1 from pg_roles where rolname = 'audtest_app') then create role audtest_app nologin; end if;
end $$;
create or replace function audtest_current_instance() returns text language sql stable as $$
	select nullif(current_setting('audtest.instance', true), '') $$;
create table audit_log (
	instance_id text not null default audtest_current_instance(),
	id bigint generated always as identity, at timestamptz not null default now(),
	actor bigint not null, action text not null, target text not null default '',
	detail ` + detail + `, primary key (instance_id, id));
alter table audit_log enable row level security;
alter table audit_log force row level security;
create policy audit_tenant on audit_log using (instance_id = audtest_current_instance()) with check (instance_id = audtest_current_instance());
grant select, insert on audit_log to audtest_app;`
}

func open(t *testing.T, db testdb.DB, inst string, text bool) auditlog.Log {
	t.Helper()
	pool, err := pgstore.Open(context.Background(), db.AppDSN, pgstore.Tenant{
		Setting: "audtest.instance", IdentityFunc: "audtest_current_instance()", ID: inst, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return auditlog.Log{Pool: pool, TextDetail: text}
}

func newDB(t *testing.T, column string) testdb.DB {
	return testdb.New(t, testdb.Spec{Product: "audtest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "audtest_app",
		FS: fstest.MapFS{"0001_audit.sql": {Data: []byte(schema(column))}}})
}

func TestNewestFirstPagedAndPerInstance(t *testing.T) {
	ctx := context.Background()
	db := newDB(t, "jsonb not null default '{}'")
	a, b := open(t, db, "inst_A", false), open(t, db, "inst_B", false)
	for _, action := range []string{"one", "two", "three"} {
		if err := a.Append(ctx, 7, action, "x:1", map[string]any{"n": 1}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := a.List(ctx, 2, 0)
	if err != nil || len(got) != 2 || got[0].Action != "three" || got[0].Actor != 7 || got[0].At == "" {
		t.Fatal(got, err)
	}
	older, err := a.List(ctx, 10, got[1].ID)
	if err != nil || len(older) != 1 || older[0].Action != "one" {
		t.Fatal(older, err)
	}
	if other, err := b.List(ctx, 10, 0); err != nil || other == nil || len(other) != 0 {
		t.Fatal(other, err)
	}
	w := httptest.NewRecorder()
	a.Handler(auditlog.Page{Default: 1, Max: 2}, func(http.ResponseWriter, error) { t.Fatal("store failed") })(
		w, httptest.NewRequest("GET", "/api/audit?limit=99", nil))
	var body struct{ Items []map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Items) != 2 {
		t.Fatal(w.Body.String(), err)
	}
}

func TestATextLogKeepsAString(t *testing.T) {
	ctx := context.Background()
	l := open(t, newDB(t, "text not null default ''"), "inst_A", true)
	if err := l.Append(ctx, 7, "a", "", "via web"); err != nil {
		t.Fatal(err)
	}
	if err := l.Append(ctx, 7, "a", "", map[string]any{}); !errors.Is(err, pgstore.ErrInvalid) {
		t.Fatal(err)
	}
	got, err := l.List(ctx, 5, 0)
	if err != nil || len(got) != 1 || got[0].Detail != "via web" {
		t.Fatal(got, err)
	}
}
