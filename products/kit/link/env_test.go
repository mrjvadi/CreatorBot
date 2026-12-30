package link

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"

	"github.com/mrjvadi/products/kit/pgstore"
	"github.com/mrjvadi/products/kit/pgstore/testdb"
	"github.com/mrjvadi/products/kit/secretbox"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// testBox is a box with a fixed key; the tests never touch a real one.
func testBox(t testing.TB, fill string) *secretbox.Box {
	t.Helper()
	b, err := secretbox.New(strings.Repeat(fill, 64))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func migration() fstest.MapFS {
	sql := `do $$ begin
	if not exists (select 1 from pg_roles where rolname = 'linktest_app') then create role linktest_app nologin; end if;
end $$;
create or replace function linktest_current_instance() returns text language sql stable as $$
	select nullif(current_setting('linktest.instance', true), '') $$;
` + SchemaSQL("linktest_current_instance", "linktest_app")
	return fstest.MapFS{"0001_links.sql": {Data: []byte(sql)}}
}

func newDB(t testing.TB) testdb.DB {
	t.Helper()
	return testdb.New(t, testdb.Spec{Product: "linktest", EnvOwner: "KIT_MIGRATE_TEST_DSN", AppRole: "linktest_app", FS: migration()})
}

func tenantPool(t testing.TB, db testdb.DB, instance string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgstore.Open(context.Background(), db.AppDSN, pgstore.Tenant{
		Setting: "linktest.instance", IdentityFunc: "linktest_current_instance()", ID: instance, MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// natsURL starts a real nats-server on a free port for the test.
func natsURL(t testing.TB) string {
	t.Helper()
	bin := natsBinary(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cmd := exec.Command(bin, "-a", "127.0.0.1", "-p", fmt.Sprint(port))
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	url := fmt.Sprintf("nats://127.0.0.1:%d", port)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if c, err := nats.Connect(url); err == nil {
			c.Close()
			return url
		}
	}
	t.Fatal("nats-server did not come up")
	return ""
}

func natsBinary(t testing.TB) string {
	t.Helper()
	if p, err := exec.LookPath("nats-server"); err == nil {
		return p
	}
	wd, _ := os.Getwd()
	for dir := wd; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		p := filepath.Join(dir, "devstack/deploy-prod/.build/redesign/natsbin/nats-server")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	t.Fatal("no nats-server on PATH or in devstack/deploy-prod/.build/redesign/natsbin")
	return ""
}

func natsConn(t testing.TB, url string) *nats.Conn {
	t.Helper()
	c, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}
