package migrations_test

import (
	"testing"

	"github.com/mrjvadi/products/kit/migrate"

	"github.com/mrjvadi/aigate/migrations"
)

// The real files load, are numbered without gaps and pass the expand-only
// lint, the same check the runner makes before it touches a database.
func TestEmbeddedFilesPassTheLint(t *testing.T) {
	ms, err := migrate.Load(migrations.FS, 0)
	if err != nil || len(ms) == 0 {
		t.Fatalf("%v %d", err, len(ms))
	}
	for i, m := range ms {
		if m.Number != i+1 {
			t.Fatalf("gap or reorder at %s", m.Version)
		}
		if v := migrate.Lint(m); len(v) != 0 {
			t.Errorf("%v", v)
		}
	}
}
