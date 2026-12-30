// Package migrations carries aigate's SQL inside the binary.
package migrations

import "embed"

// FS holds 0*.sql, at its root.
//
//go:embed 0*.sql
var FS embed.FS
