package payments

import (
	"context"
	_ "embed" // schema.sql is the one copy of the DDL
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

//go:embed schema.sql
var schemaSQL string

// Tables are the tables the engine needs, for a product's lists (RLS tests,
// backup, export).
func Tables() []string {
	return []string{"pay_methods", "pay_cards", "pay_access", "pay_details", "pay_deposits", "pay_events"}
}

// SchemaSQL is the DDL with the product's own names filled in: the name of its
// identity function (without parentheses) and its application role.
func SchemaSQL(currentInstanceFn, appRole string) string {
	return strings.NewReplacer("CURRENT_INSTANCE", currentInstanceFn, "APP_ROLE", appRole).Replace(schemaSQL)
}

// AssertSchema fails t unless ownerDSN's database has every table with forced
// row-level security and every column the DDL declares.
func AssertSchema(t testing.TB, ownerDSN string) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, ownerDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	for _, table := range Tables() {
		var forced bool
		if err := c.QueryRow(ctx, `select relforcerowsecurity and relrowsecurity from pg_class where oid = to_regclass($1)`, table).Scan(&forced); err != nil {
			t.Fatalf("payments schema: table %s is missing: %v", table, err)
		}
		if !forced {
			t.Errorf("payments schema: %s has no forced row-level security", table)
		}
		for _, col := range columnsOf(table) {
			var ok bool
			err := c.QueryRow(ctx, `select exists (select 1 from information_schema.columns where table_name = $1 and column_name = $2)`, table, col).Scan(&ok)
			if err != nil || !ok {
				t.Errorf("payments schema: %s.%s is missing (%v)", table, col, err)
			}
		}
	}
}

// columnsOf reads a table's column names from the DDL.
func columnsOf(table string) []string {
	_, rest, _ := strings.Cut(schemaSQL, "create table "+table+" (")
	body, _, _ := strings.Cut(rest, "\n);")
	var out []string
	for _, line := range strings.Split(body, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		switch f[0] {
		case "primary", "unique", "foreign", "check", "--":
		default:
			out = append(out, f[0])
		}
	}
	return out
}
