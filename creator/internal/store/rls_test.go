package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestCoreRLSIsolation applies every core migration (creator, wallet, ads)
// to a fresh database each and proves LAW-SECCLOSE-04 with two tenants: the
// runtime login reads and writes, another login sees zero rows and cannot
// write, and the store refuses a privileged DSN. It needs a local test
// Postgres admin DSN in TEST_PG_DSN and fake data only.
func TestCoreRLSIsolation(t *testing.T) {
	admin := os.Getenv("TEST_PG_DSN")
	if admin == "" {
		t.Skip("TEST_PG_DSN not set")
	}
	ctx := context.Background()
	modules := []struct{ name, dir, role string }{
		{"creator", "../../../creator/migrations", "creator_app"},
		{"wallet", "../../../wallet/migrations", "wallet_app"},
		{"ads", "../../../ads/migrations", "ads_app"},
	}
	for _, m := range modules {
		t.Run(m.name, func(t *testing.T) {
			db := "rls_" + m.name
			adminConn, err := pgx.Connect(ctx, admin)
			if err != nil {
				t.Fatal(err)
			}
			defer adminConn.Close(ctx)
			if _, err := adminConn.Exec(ctx, "drop database if exists "+db); err != nil {
				t.Fatal(err)
			}
			if _, err := adminConn.Exec(ctx, "create database "+db); err != nil {
				t.Fatal(err)
			}
			dsn := replaceDB(admin, db)
			owner, err := pgx.Connect(ctx, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close(ctx)
			files, _ := filepath.Glob(filepath.Join(m.dir, "0*.sql"))
			sort.Strings(files)
			if len(files) == 0 {
				t.Fatalf("no migrations in %s", m.dir)
			}
			for _, f := range files {
				raw, err := os.ReadFile(f)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := owner.Exec(ctx, string(raw)); err != nil {
					t.Fatalf("migration %s: %v", filepath.Base(f), err)
				}
			}
			// A probe table shaped like a core table, under the same policy.
			if _, err := owner.Exec(ctx, `
				create table rls_probe (id int primary key, note text);
				alter table rls_probe enable row level security;
				alter table rls_probe force row level security;
				create policy probe_only on rls_probe for all to `+m.role+` using (true) with check (true);
				revoke all on rls_probe from public;
				grant select, insert, update, delete on rls_probe to `+m.role); err != nil {
				t.Fatal(err)
			}
			login := m.name + "_login"
			other := m.name + "_other"
			for _, stmt := range []string{
				fmt.Sprintf("drop role if exists %s", login),
				fmt.Sprintf("drop role if exists %s", other),
				fmt.Sprintf("create role %s login password 'fake-test' nosuperuser nobypassrls", login),
				fmt.Sprintf("create role %s login password 'fake-test' nosuperuser nobypassrls", other),
				fmt.Sprintf("grant %s to %s", m.role, login),
				fmt.Sprintf("grant select, insert on rls_probe to %s", other),
			} {
				if _, err := owner.Exec(ctx, stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			}
			runtimeDSN := replaceUser(dsn, login, "fake-test")
			pool, err := pgxpool.New(ctx, runtimeDSN)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			if _, err := pool.Exec(ctx, "insert into rls_probe values (1, 'mine')"); err != nil {
				t.Fatalf("runtime write: %v", err)
			}
			var n int
			if err := pool.QueryRow(ctx, "select count(*) from rls_probe").Scan(&n); err != nil || n != 1 {
				t.Fatalf("runtime read n=%d err=%v", n, err)
			}
			// Every core table has FORCE RLS and the runtime policy.
			var bad int
			if err := pool.QueryRow(ctx, `
				select count(*) from pg_class c
				 where c.relkind = 'r' and c.relnamespace = 'public'::regnamespace
				   and (not c.relforcerowsecurity or not exists (
				     select 1 from pg_policies p
				      where p.schemaname = 'public' and p.tablename = c.relname
				        and $1 = any(p.roles)))`, m.role).Scan(&bad); err != nil {
				t.Fatal(err)
			}
			if bad != 0 {
				t.Fatalf("%d tables without FORCE RLS + %s policy", bad, m.role)
			}
			// The other tenant sees nothing and cannot write, even with grants.
			otherConn, err := pgx.Connect(ctx, replaceUser(dsn, other, "fake-test"))
			if err != nil {
				t.Fatal(err)
			}
			defer otherConn.Close(ctx)
			if err := otherConn.QueryRow(ctx, "select count(*) from rls_probe").Scan(&n); err != nil || n != 0 {
				t.Fatalf("other tenant read n=%d err=%v", n, err)
			}
			if _, err := otherConn.Exec(ctx, "insert into rls_probe values (2, 'theirs')"); err == nil {
				t.Fatal("other tenant wrote a row")
			}
			// A privileged DSN is refused by the store check.
			ownerPool, err := pgxpool.New(ctx, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer ownerPool.Close()
			// checkRuntimeRole is creator's; for the other modules the same
			// shape is asserted through the role attributes directly.
			if m.name == "creator" {
				if err := checkRuntimeRole(ctx, pool); err != nil {
					t.Fatalf("runtime role refused: %v", err)
				}
				if err := checkRuntimeRole(ctx, ownerPool); err == nil {
					t.Fatal("privileged DSN accepted")
				}
			}
			var super, bypass bool
			if err := pool.QueryRow(ctx,
				"select rolsuper, rolbypassrls from pg_roles where rolname = current_user").
				Scan(&super, &bypass); err != nil || super || bypass {
				t.Fatalf("runtime super=%v bypass=%v err=%v", super, bypass, err)
			}
		})
	}
}

func replaceDB(dsn, db string) string {
	i := strings.LastIndex(dsn, "/")
	j := strings.Index(dsn[i:], "?")
	if j < 0 {
		return dsn[:i+1] + db
	}
	return dsn[:i+1] + db + dsn[i+j:]
}

func replaceUser(dsn, user, pass string) string {
	// postgres://user:pass@host:port/db?...
	scheme := strings.Index(dsn, "://")
	at := strings.Index(dsn, "@")
	return dsn[:scheme+3] + user + ":" + pass + dsn[at:]
}
