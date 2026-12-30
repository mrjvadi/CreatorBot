package adminstore_test

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/mrjvadi/products/kit/admins"
	"github.com/mrjvadi/products/kit/adminstore"
	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
)

type perms struct{ Read, Write, Manage bool }

func (p perms) Has(x admins.Permission) bool {
	switch x {
	case "read":
		return p.Read
	case "write":
		return p.Write
	case "manage":
		return p.Manage
	}
	return false
}

const schema = `do $$ begin
	if not exists (select 1 from pg_roles where rolname = 'admtest_app') then create role admtest_app nologin; end if;
end $$;
create or replace function admtest_current_instance() returns text language sql stable as $$
	select nullif(current_setting('admtest.instance', true), '') $$;
create table admins (
	instance_id text not null default admtest_current_instance(),
	telegram_id bigint not null, is_owner boolean not null default false,
	can_read boolean not null default false, can_write boolean not null default false, can_manage boolean not null default false,
	added_by bigint, created_at timestamptz not null default now(),
	primary key (instance_id, telegram_id));
alter table admins enable row level security;
alter table admins force row level security;
create policy admins_tenant on admins using (instance_id = admtest_current_instance()) with check (instance_id = admtest_current_instance());
grant select, insert, update, delete on admins to admtest_app;`

var spec = adminstore.Spec[perms]{
	Cols:  []string{"can_read", "can_write", "can_manage"},
	Ptrs:  func(p *perms) []any { return []any{&p.Read, &p.Write, &p.Manage} },
	Vals:  func(p perms) []any { return []any{p.Read, p.Write, p.Manage} },
	Full:  perms{true, true, true},
	Rules: admins.Rules[perms]{Catalog: []admins.Permission{"read", "write", "manage"}, Manage: "manage"},
}

func open(t *testing.T, db testdb.DB, inst string) *adminstore.Store[perms] {
	t.Helper()
	pool, err := pgstore.Open(context.Background(), db.AppDSN, pgstore.Tenant{
		Setting: "admtest.instance", IdentityFunc: "admtest_current_instance()", ID: inst, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return adminstore.New(pool, spec)
}

func newDB(t *testing.T) testdb.DB {
	return testdb.New(t, testdb.Spec{Product: "admtest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "admtest_app",
		FS: fstest.MapFS{"0001_admins.sql": {Data: []byte(schema)}}})
}

func TestTheOwnerChangesAdminsAndTheRuleAndTenantsHold(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	a, b := open(t, db, "inst_A"), open(t, db, "inst_B")
	if err := a.EnsureOwner(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.EnsureOwner(ctx, 1); err != nil {
		t.Fatal("EnsureOwner is not idempotent", err)
	}
	if got, err := a.Admin(ctx, 1); err != nil || !got.IsOwner || got.Perms != (perms{true, true, true}) {
		t.Fatal(got, err)
	}
	// the owner adds a manager who may read and manage, nothing else
	if _, err := a.Change(ctx, 1, 2, &perms{Read: true, Manage: true}); err != nil {
		t.Fatal(err)
	}
	// the manager cannot hand out a right they lack
	if _, err := a.Change(ctx, 2, 3, &perms{Write: true}); !errors.Is(err, admins.ErrNotAllowed) {
		t.Fatalf("a manager gave a right they lack: %v", err)
	}
	if got, err := a.Change(ctx, 2, 3, &perms{Read: true}); err != nil || got.Perms != (perms{Read: true}) {
		t.Fatal(got, err)
	}
	if list, _ := a.List(ctx); len(list) != 3 || !list[0].IsOwner {
		t.Fatalf("list = %+v", list)
	}
	if _, err := a.Change(ctx, 1, 1, nil); !errors.Is(err, admins.ErrOwnerFixed) {
		t.Fatalf("owner removed: %v", err)
	}
	if _, err := a.Change(ctx, 2, 3, nil); err != nil {
		t.Fatal(err)
	}
	if ok, _ := a.IsAdmin(ctx, 3); ok {
		t.Fatal("a removed admin is still an admin")
	}
	// tenant B sees none of it and cannot act on it
	if list, _ := b.List(ctx); len(list) != 0 {
		t.Fatal("B sees A's admins")
	}
	if _, err := b.Change(ctx, 1, 2, nil); !errors.Is(err, pgstore.ErrNotFound) {
		t.Fatalf("B changed A's admins: %v", err)
	}
}

func TestOneOwnerKeepsTheFirstOwner(t *testing.T) {
	ctx := context.Background()
	db := newDB(t)
	first := open(t, db, "inst_A")
	one := spec
	one.OneOwner = true
	pool, err := pgstore.Open(ctx, db.AppDSN, pgstore.Tenant{
		Setting: "admtest.instance", IdentityFunc: "admtest_current_instance()", ID: "inst_A", MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := adminstore.New(pool, one)
	for _, id := range []int64{1, 1, 9} {
		if err := s.EnsureOwner(ctx, id); err != nil {
			t.Fatal(id, err)
		}
	}
	all, err := first.List(ctx)
	if err != nil || len(all) != 1 || all[0].TelegramID != 1 || !all[0].IsOwner {
		t.Fatal(all, err)
	}
}
