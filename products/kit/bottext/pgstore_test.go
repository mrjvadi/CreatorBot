package bottext

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
)

func newDB(t *testing.T) testdb.DB {
	t.Helper()
	sql := `do $$ begin
	if not exists (select 1 from pg_roles where rolname = 'bottexttest_app') then create role bottexttest_app nologin; end if;
end $$;
create or replace function bottexttest_current_instance() returns text language sql stable as $$
	select nullif(current_setting('bottexttest.instance', true), '') $$;
` + SchemaSQL("bottexttest_current_instance", "bottexttest_app")
	return testdb.New(t, testdb.Spec{Product: "bottexttest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "bottexttest_app",
		FS: fstest.MapFS{"0001_texts.sql": {Data: []byte(sql)}}})
}

func tenantPool(t *testing.T, db testdb.DB, instance string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgstore.Open(context.Background(), db.AppDSN, pgstore.Tenant{
		Setting: "bottexttest.instance", IdentityFunc: "bottexttest_current_instance()", ID: instance, MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestTheSchemaOfTheMigrationMatchesWhatTheStoreExpects(t *testing.T) {
	AssertSchema(t, tenantPool(t, newDB(t), "a"))
}

func TestPGKeepsOverridesHistoryAndFailures(t *testing.T) {
	st := NewPGStore(tenantPool(t, newDB(t), "a"))
	ctx := t.Context()
	if s, err := st.Load(ctx); err != nil || s.Version != 0 || len(s.Overrides) != 0 {
		t.Fatal(s, err)
	}
	if err := st.RecordFailure(ctx, "welcome", ReasonEmpty); err != nil {
		t.Fatal(err)
	}
	for i := range HistoryKept + 2 {
		s, err := st.Save(ctx, 7, int64(i), map[string]Override{"welcome": {Value: ptr(strconv.Itoa(i))}, "btn.help": {Hidden: true}})
		if err != nil || s.Version != int64(i+1) || *s.Overrides["welcome"].Value != strconv.Itoa(i) || !s.Overrides["btn.help"].Hidden {
			t.Fatal(s, err)
		}
	}
	revs, err := st.History(ctx, "welcome")
	if err != nil || len(revs) != HistoryKept || *revs[0].Value != strconv.Itoa(HistoryKept+1) || revs[0].Actor != 7 {
		t.Fatal(len(revs), err)
	}
	if f, err := st.Failures(ctx); err != nil || len(f) != 0 {
		t.Fatal("saving a key forgets its failure", f, err)
	}
	s, err := st.Save(ctx, 7, HistoryKept+2, map[string]Override{"welcome": {}, "btn.help": {}})
	if err != nil || len(s.Overrides) != 0 {
		t.Fatal(s, err)
	}
}

func TestConcurrentSavesOfOneVersionLetExactlyOneWin(t *testing.T) {
	st := NewPGStore(tenantPool(t, newDB(t), "a"))
	ctx := t.Context()
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := st.Save(ctx, 1, 0, map[string]Override{"welcome": {Value: ptr(strconv.Itoa(i))}})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	won := 0
	for err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, ErrVersion):
			t.Error(err)
		}
	}
	if revs, err := st.History(ctx, "welcome"); won != 1 || err != nil || len(revs) != 1 {
		t.Fatal(won, len(revs), err)
	}
}

func TestAnotherInstanceSeesAndChangesNothing(t *testing.T) {
	db := newDB(t)
	a, b := NewPGStore(tenantPool(t, db, "a")), NewPGStore(tenantPool(t, db, "b"))
	ctx := t.Context()
	if _, err := a.Save(ctx, 1, 0, map[string]Override{"welcome": {Value: ptr("a")}}); err != nil {
		t.Fatal(err)
	}
	if err := a.RecordFailure(ctx, "pay", ReasonEmpty); err != nil {
		t.Fatal(err)
	}
	s, err := b.Load(ctx)
	h, herr := b.History(ctx, "welcome")
	f, ferr := b.Failures(ctx)
	if err != nil || herr != nil || ferr != nil || s.Version != 0 || len(s.Overrides)+len(h)+len(f) != 0 {
		t.Fatal(s, h, f, err, herr, ferr)
	}
	if _, err := b.Save(ctx, 2, 0, map[string]Override{"welcome": {}}); err != nil {
		t.Fatal(err)
	}
	if s, err := a.Load(ctx); err != nil || *s.Overrides["welcome"].Value != "a" {
		t.Fatal(s, err)
	}
}
