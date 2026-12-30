// Package fingerprint says when two error lines are the same error.
package fingerprint

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

var (
	ids    = regexp.MustCompile(`\binst[:-][A-Za-z0-9_-]+|\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F-]{9,}|\b[0-9a-fA-F]*[0-9][0-9a-fA-F]{7,}\b`) //nolint:gochecknoglobals // compiled once
	quoted = regexp.MustCompile(`"[^"]*"|'[^']*'`)                                                                                                //nolint:gochecknoglobals // compiled once
	digits = regexp.MustCompile(`[0-9]+`)                                                                                                         //nolint:gochecknoglobals // compiled once
)

// Normal is a message without its numbers and identifiers.
func Normal(s string) string {
	s = ids.ReplaceAllString(s, "#")
	s = quoted.ReplaceAllString(s, `"…"`)
	return digits.ReplaceAllString(s, "#")
}

// Of identifies an error: who logged it, what it said without the variable
// parts, and its code.
func Of(source, kind, message, errText, code string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{source, kind, Normal(message), Normal(errText), code}, "\x00")))
	return hex.EncodeToString(sum[:16])
}
