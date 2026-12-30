// Package testdb gives the monitor's tests a fresh migrated database and a
// real nats-server.
package testdb

import (
	"testing"

	"github.com/mrjvadi/products/kit/pgstore/testdb"

	"github.com/mrjvadi/monitor/migrations"
)

// EnvOwner is a superuser DSN of the test server.
const EnvOwner = "MONITOR_TEST_OWNER_DSN"

// New migrates a fresh database and drops it at cleanup.
func New(t testing.TB) testdb.DB {
	t.Helper()
	return testdb.New(t, testdb.Spec{Product: "monitor", EnvOwner: EnvOwner, AppRole: "monitor_app", FS: migrations.FS})
}
