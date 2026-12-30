// Package storetest gives tests a fresh, migrated database. A missing
// KIT_MIGRATE_TEST_DSN fails the test: a silently skipped database test proves nothing.
package storetest

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/mrjvadi/groupwatch/internal/store"
)

// New creates a database, opens the store on it (which migrates) and drops it at cleanup.
func New(t testing.TB) *store.Store {
	t.Helper()
	admin := os.Getenv("KIT_MIGRATE_TEST_DSN")
	if admin == "" {
		t.Fatal("KIT_MIGRATE_TEST_DSN is not set")
	}
	ctx := context.Background()
	c, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1e9))
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("groupwatch_t_%d", n.Int64())
	if _, err := c.Exec(ctx, `create database `+name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	st, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		st.Close()
		_, _ = c.Exec(ctx, `drop database if exists `+name+` with (force)`)
		_ = c.Close(ctx)
	})
	return st
}
