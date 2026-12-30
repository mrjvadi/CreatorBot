// Package testdb gives the agent's tests a fresh migrated database.
package testdb

import (
	"testing"

	"github.com/mrjvadi/products/kit/pgstore/testdb"

	"github.com/mrjvadi/nilagent/migrations"
)

// EnvOwner is a superuser DSN of the test server.
const EnvOwner = "NILAGENT_TEST_OWNER_DSN"

// New migrates a fresh database and returns the app role's DSN.
func New(t testing.TB) string {
	t.Helper()
	return testdb.New(t, testdb.Spec{Product: "nilagent", EnvOwner: EnvOwner, AppRole: "nilagent_app",
		FS: migrations.FS, ProbeTable: "settings"}).AppDSN
}
