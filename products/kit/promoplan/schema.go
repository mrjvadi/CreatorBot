package promoplan

import (
	_ "embed" // schema.sql is the one copy of the DDL
	"strings"
)

//go:embed schema.sql
var schemaSQL string

// SchemaSQL is the DDL with the product's own names filled in, for a product
// that builds its migration from it and for tests.
func SchemaSQL(currentInstanceFn, appRole string) string {
	return strings.NewReplacer("CURRENT_INSTANCE", currentInstanceFn, "APP_ROLE", appRole).Replace(schemaSQL)
}
