// Package testdb gives a product's tests a fresh database migrated with its
// real files, and a login in the app role (no ownership, no BYPASSRLS), like
// production.
package testdb

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"math/big"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"

	"github.com/mrjvadi/products/kit/migrate"
)

// Spec is what differs between products.
type Spec struct {
	Product       string // "guardian": names the databases and the lock key
	EnvOwner      string // superuser DSN variable, e.g. GUARDIAN_TEST_OWNER_DSN
	AppRole       string // the group role the app login joins, e.g. guardian_app
	FS            fs.FS  // the embedded migrations
	LegacyThrough int
	ProbeTable    string
}

// DB is one fresh database.
type DB struct{ OwnerDSN, AppDSN, Name string }

// New migrates a fresh database and drops it at cleanup. A missing env var
// FAILS the test: a silently skipped isolation test proves nothing.
func New(t testing.TB, s Spec) DB {
	t.Helper()
	admin := os.Getenv(s.EnvOwner)
	if admin == "" {
		t.Fatalf("%s is not set", s.EnvOwner)
	}
	ctx := context.Background()
	c, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	// Migrations create the shared app role with check-then-create, which
	// races when parallel tests migrate fresh databases on one server.
	// Serialize setup per product on this session; released at Close.
	if _, err := c.Exec(ctx, `select pg_advisory_lock(hashtext($1))`, "testdb:"+s.Product); err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("%s_t_%d_%d", s.Product, time.Now().UnixNano()%1e9, randomSuffix())
	if _, err := c.Exec(ctx, `create database `+name); err != nil {
		t.Fatal(err)
	}
	ownerDSN := dsnFor(t, admin, name, "", "")
	r := &migrate.Runner{
		DSN: ownerDSN, LockKey: productv1.MigrateLockKey(s.Product), LockTimeout: time.Minute, FS: s.FS,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Product: s.Product,
		LegacyThrough: s.LegacyThrough, ProbeTable: s.ProbeTable,
	}
	if _, err := r.Up(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	role := name + "_app"
	if _, err := c.Exec(ctx, fmt.Sprintf(`create role %s login password 'app' in role %s`, role, s.AppRole)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { drop(admin, name, role) })
	return DB{OwnerDSN: ownerDSN, AppDSN: dsnFor(t, admin, name, role, "app"), Name: name}
}

func drop(admin, name, role string) {
	ctx := context.Background()
	c, err := pgx.Connect(ctx, admin)
	if err != nil {
		return
	}
	defer c.Close(ctx)
	_, _ = c.Exec(ctx, `drop database if exists `+name+` with (force)`)
	_, _ = c.Exec(ctx, `drop role if exists `+role)
}

// dsnFor is base with another database and, when user is set, another login.
func dsnFor(t testing.TB, base, db, user, pass string) string {
	t.Helper()
	cfg, err := pgx.ParseConfig(base)
	if err != nil {
		t.Fatal(err)
	}
	if user == "" {
		user, pass = cfg.User, cfg.Password
	}
	u := url.URL{Scheme: "postgres", User: url.UserPassword(user, pass), Host: fmt.Sprintf("%s:%d", cfg.Host, cfg.Port), Path: "/" + db, RawQuery: "sslmode=disable"}
	return u.String()
}

// randomSuffix keeps two runs that start in the same nanosecond apart.
func randomSuffix() int64 {
	n, err := rand.Int(rand.Reader, big.NewInt(1e6))
	if err != nil {
		return 0
	}
	return n.Int64()
}
