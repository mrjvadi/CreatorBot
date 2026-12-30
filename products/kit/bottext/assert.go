package bottext

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AssertSchema fails the test unless the database behind pool (the product's
// app role) has the tables of SchemaSQL with Row-Level Security forced.
func AssertSchema(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	var n int
	err := pool.QueryRow(context.Background(), `select count(*) from pg_class
		where relname = any(array['bot_text_state','bot_texts','bot_text_history','bot_text_failures'])
		and relrowsecurity and relforcerowsecurity`).Scan(&n)
	if err != nil || n != 4 {
		t.Fatalf("bottext: %d of 4 tables exist with forced row security: %v", n, err)
	}
	s := NewPGStore(pool)
	if _, err := s.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.History(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Failures(context.Background()); err != nil {
		t.Fatal(err)
	}
}
