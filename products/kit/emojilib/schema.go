package emojilib

import (
	_ "embed"
	"strings"
)

//go:embed schema.sql
var schema string

// SchemaSQL is schema.sql for a product's instance function and role.
func SchemaSQL(currentInstance, appRole string) string {
	return strings.NewReplacer("CURRENT_INSTANCE", currentInstance, "APP_ROLE", appRole).Replace(schema)
}
