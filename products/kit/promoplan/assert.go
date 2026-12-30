package promoplan

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// AssertSchema fails the test unless the migrated database has promo_plans as
// schema.sql defines it: same columns and types, the (instance_id, provider)
// key, and row-level security enabled, forced and with an instance policy.
func AssertSchema(t testing.TB, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	want := map[string]string{"instance_id": "text", "provider": "text", "rev": "bigint",
		"valid_until": "timestamp with time zone", "plan": "jsonb", "pulled_at": "timestamp with time zone"}
	rows, err := pool.Query(ctx, `select column_name, data_type from information_schema.columns
		where table_name = 'promo_plans' and table_schema = current_schema()`)
	if err != nil {
		t.Fatalf("promoplan schema: %v", err)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var name, typ string
		if err := rows.Scan(&name, &typ); err != nil {
			t.Fatalf("promoplan schema: %v", err)
		}
		got[name] = typ
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("promoplan schema: %v", err)
	}
	for name, typ := range want {
		if got[name] != typ {
			t.Errorf("promo_plans column %s: have %q, want %q", name, got[name], typ)
		}
	}
	if len(got) != len(want) {
		t.Errorf("promo_plans has %d columns, schema.sql defines %d", len(got), len(want))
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
		from pg_class c where c.relname = 'promo_plans' and c.relkind = 'r' and pg_table_is_visible(c.oid)`).Scan(&enabled, &forced, &policies, &pk)
	if err != nil {
		t.Fatalf("promoplan schema: %v", err)
	}
	if !enabled || !forced || policies == 0 {
		t.Errorf("promo_plans must have row-level security enabled (%v), forced (%v) and an instance policy (%d)", enabled, forced, policies)
	}
	if want := "PRIMARY KEY (instance_id, provider)"; pk != want {
		t.Errorf("promo_plans primary key is %q, want %q", pk, want)
	}
}
