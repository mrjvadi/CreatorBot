package emojilib

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AssertSchema fails the test when the database behind pool (the product's
// application role) does not match schema.sql.
func AssertSchema(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	s := PGStore{Pool: pool}
	n, err := s.Add(ctx, []Emoji{{ID: "5368324170671202286", Alt: "👍", Kind: KindStatic, Source: FromMessage, AddedBy: 6_000_000_001}})
	if err != nil || n != 1 {
		t.Fatalf("emoji_items cannot be written: %d %v", n, err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || list[0].AddedBy != 6_000_000_001 {
		t.Fatalf("emoji_items cannot be read: %v %v", list, err)
	}
	var forced bool
	err = pool.QueryRow(ctx, `select relrowsecurity and relforcerowsecurity from pg_class where relname = 'emoji_items'`).Scan(&forced)
	if err != nil || !forced {
		t.Fatalf("emoji_items must force row level security: %v", err)
	}
	if err := s.Remove(ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}
}
