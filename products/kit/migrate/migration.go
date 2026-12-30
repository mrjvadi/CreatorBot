// Package migrate applies a product's schema changes: the runner behind
// `<product>d migrate` (agentmanager/UPGRADE.md §4.7, product/v1/migrate.go).
//
// Files are numbered NNNN_name.sql and applied in order. Every applied file is
// recorded in schema_migrations with its checksum; a recorded file whose
// content later changes stops the run. The whole run holds one advisory lock,
// so two runners on one database serialize.
//
// Files numbered up to the product's legacy bound predate the runner: they
// carry their own begin/commit and were applied by psql. They are run as they are (fresh database) or adopted
// without running (Baseline). Every later file is wrapped in a transaction by
// the runner, must not contain one, and must pass the expand-only lint.
package migrate

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Header lines a file may carry.
const (
	noTxMarker = "-- migrate: no-transaction"
)

var contractHeader = regexp.MustCompile(`(?m)^--\s*contract:\s*requires\s*>=\s*\S+`)

var fileName = regexp.MustCompile(`^(\d{4})_[a-z0-9]+(?:_[a-z0-9]+)*\.sql$`)

// Migration is one embedded SQL file.
type Migration struct {
	Version  string // file name without .sql, e.g. "0014_ban_placeholder"
	Number   int
	SQL      string
	Checksum string // sha256 hex of the file bytes
	// NoTx is set by a "-- migrate: no-transaction" line: the file is one
	// statement (CREATE INDEX CONCURRENTLY) that cannot run in a transaction.
	NoTx bool
	// Contract is a file named *_contract.sql: it may do what the expand-only
	// lint refuses.
	Contract bool
	legacy   bool
}

// Legacy reports whether the file predates the runner (carries its own
// begin/commit and is never wrapped).
func (m Migration) Legacy() bool { return m.legacy }

// Load reads the numbered files at the root of fsys, in order. A file whose
// name starts with a digit but is not NNNN_name.sql, or a repeated number, is
// an error: it would otherwise be skipped or ordered by accident. Files
// numbered up to legacyThrough are the ones that predate the runner.
func Load(fsys fs.FS, legacyThrough int) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	var out []Migration
	seen := map[int]string{}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".sql") {
			continue
		}
		m := fileName.FindStringSubmatch(n)
		if m == nil {
			return nil, fmt.Errorf("migrate: %q is not named NNNN_name.sql", n)
		}
		num, _ := strconv.Atoi(m[1])
		if prev, dup := seen[num]; dup {
			return nil, fmt.Errorf("migrate: %q and %q have the same number", prev, n)
		}
		seen[num] = n
		b, err := fs.ReadFile(fsys, n)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(b)
		text := string(b)
		base := strings.TrimSuffix(n, ".sql")
		out = append(out, Migration{
			Version:  base,
			Number:   num,
			SQL:      text,
			Checksum: hex.EncodeToString(sum[:]),
			NoTx:     hasLine(text, noTxMarker),
			Contract: strings.HasSuffix(base, "_contract"),
			legacy:   num <= legacyThrough,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out, nil
}

func hasLine(text, line string) bool {
	for _, l := range strings.Split(text, "\n") {
		if strings.EqualFold(strings.TrimSpace(l), line) {
			return true
		}
	}
	return false
}
