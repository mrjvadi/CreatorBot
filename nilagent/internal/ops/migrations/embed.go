// Package migrations holds nilopsd's schema.
package migrations

import "embed"

// FS is the migration files.
//
//go:embed *.sql
var FS embed.FS
