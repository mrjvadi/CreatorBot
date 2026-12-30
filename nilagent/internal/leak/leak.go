// Package leak is the last look at everything that leaves: a text that carries
// one of the service's secrets, however lightly disguised, is not sent. The
// model never holds a secret; this is for the day something else goes wrong.
package leak

import (
	"encoding/base64"
	"encoding/hex"
	"slices"
	"strings"
	"unicode"
)

// Shorter strings would match ordinary words.
const shortest = 8

// Filter holds the forms a secret may be written in.
type Filter struct{ forms []string }

// New watches for secrets; empty and very short ones are left out.
func New(secrets ...string) *Filter {
	f := &Filter{}
	for _, s := range secrets {
		s = strings.TrimSpace(s)
		if len(s) < shortest {
			continue
		}
		f.add(s)
		// A bot token's second half is the secret part.
		if _, after, ok := strings.Cut(s, ":"); ok && len(after) >= shortest {
			f.add(after)
		}
	}
	return f
}

func (f *Filter) add(s string) {
	f.forms = append(f.forms, fold(s), fold(reverse(s)), strings.ToLower(hex.EncodeToString([]byte(s))))
	// Base64 of a text that holds the secret anywhere: its three alignments,
	// without the characters that depend on the neighbours.
	for skip := range 3 {
		enc := base64.RawStdEncoding.EncodeToString(append(make([]byte, skip), s...))
		from, to := []int{0, 2, 3}[skip], len(enc)-2
		if to-from >= shortest {
			f.forms = append(f.forms, fold(enc[from:to]))
		}
	}
}

// fold drops spacing and punctuation put between characters, and case.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func reverse(s string) string {
	r := []rune(s)
	slices.Reverse(r)
	return string(r)
}

// Leaks reports whether text carries a secret.
func (f *Filter) Leaks(text string) bool {
	if f == nil {
		return false
	}
	t := fold(text)
	for _, form := range f.forms {
		if len(form) >= shortest && strings.Contains(t, form) {
			return true
		}
	}
	return false
}
