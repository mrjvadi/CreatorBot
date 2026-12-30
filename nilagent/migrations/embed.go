// Package migrations is the agent's schema.
package migrations

import "embed"

// FS holds the numbered SQL files.
//
//go:embed 0*.sql
var FS embed.FS
