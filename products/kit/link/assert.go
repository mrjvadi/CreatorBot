package link

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

type column struct {
	name, typ string
	nullable  bool
}

func expectedColumns() []column {
	return []column{
		{"instance_id", "text", false}, {"address", "text", false}, {"product", "text", false},
		{"role", "text", false}, {"username", "text", false}, {"label", "text", false},
		{"key_id", "integer", false}, {"key_sealed", "bytea", false},
		{"next_key_id", "integer", true}, {"next_key_sealed", "bytea", true},
		{"connected_at", "timestamp with time zone", true}, {"last_seen_at", "timestamp with time zone", true},
		{"last_error", "text", false}, {"created_at", "timestamp with time zone", false},
		{"rotated_at", "timestamp with time zone", true},
	}
}

// AssertSchema fails the test unless the migrated database has the pairing
// table exactly as schema.sql defines it: same columns and types, the
// (instance_id, address) key, row-level security enabled and forced, and a
// policy. A product calls it with its application pool so its migration
// cannot drift from what PGStore reads and writes.
func AssertSchema(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx, `select column_name, data_type, is_nullable = 'YES'
		from information_schema.columns where table_name = 'bot_links' and table_schema = current_schema()`)
	if err != nil {
		t.Fatalf("link schema: %v", err)
	}
	defer rows.Close()
	got := map[string]column{}
	for rows.Next() {
		var c column
		if err := rows.Scan(&c.name, &c.typ, &c.nullable); err != nil {
			t.Fatalf("link schema: %v", err)
		}
		got[c.name] = c
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("link schema: %v", err)
	}
	want := expectedColumns()
	if len(got) != len(want) {
		t.Errorf("bot_links has %d columns, schema.sql defines %d", len(got), len(want))
	}
	for _, w := range want {
		if g, ok := got[w.name]; !ok || g != w {
			t.Errorf("bot_links column %s: have %+v, want %+v", w.name, g, w)
		}
	}
	assertIsolation(ctx, t, pool)
}

func assertIsolation(ctx context.Context, t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	var enabled, forced bool
	var policies int
	var pk string
	err := pool.QueryRow(ctx, `select c.relrowsecurity, c.relforcerowsecurity,
		(select count(*) from pg_policies p where p.tablename = c.relname and p.qual like '%instance_id%'),
		coalesce((select pg_get_constraintdef(k.oid) from pg_constraint k where k.conrelid = c.oid and k.contype = 'p'), '')
		from pg_class c where c.relname = 'bot_links' and c.relkind = 'r' and pg_table_is_visible(c.oid)`).Scan(&enabled, &forced, &policies, &pk)
	if err != nil {
		t.Fatalf("link schema: %v", err)
	}
	if !enabled || !forced || policies == 0 {
		t.Errorf("bot_links must have row-level security enabled (%v), forced (%v) and an instance policy (%d)", enabled, forced, policies)
	}
	if want := "PRIMARY KEY (instance_id, address)"; pk != want {
		t.Errorf("bot_links primary key is %q, want %q", pk, want)
	}
}
