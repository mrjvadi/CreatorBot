package tonwatch

import (
	"regexp"
	"strings"

	"github.com/mrjvadi/creator/internal/store"
)

// Two memo shapes exist.
//
//   - Short (current): "TP-" + 8 Crockford base32 characters, e.g. TP-7K3Q9MXA.
//     People type it, so matching is forgiving: see Candidates.
//   - Legacy: "TP-<uuid v4>", written by creator before migration 0016. Top-ups
//     still pending with one keep matching exactly as before: see ParseMemo.

// memoRE is the legacy matcher: the comment must be exactly one uuid memo.
var memoRE = regexp.MustCompile(`^(?i)tp-?([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)

// ParseMemo is the legacy path. It reads a comment and returns the normalised
// uuid memo ("TP-" + lower-case uuid) or false. The comment must be the memo
// and nothing else.
func ParseMemo(comment string) (string, bool) {
	m := memoRE.FindStringSubmatch(strings.TrimSpace(comment))
	if m == nil {
		return "", false
	}
	return "TP-" + strings.ToLower(m[1]), true
}

// Normalize is the one normalisation both sides use. It upper-cases s, decodes
// the Crockford equivalences (O -> 0, I and L -> 1) and drops everything that
// is not a letter or digit (spaces, '-', '_', punctuation). The result holds
// only [0-9A-Z]; 'U' stays, and is simply not in the alphabet.
func Normalize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch {
		case r == 'O':
			b.WriteByte('0')
		case r == 'I' || r == 'L':
			b.WriteByte('1')
		case r >= '0' && r <= '9', r >= 'A' && r <= 'Z':
			b.WriteRune(r)
		}
	}
	return b.String()
}

// maxCandidates bounds the database lookups one comment can cause.
const maxCandidates = 32

// Candidates returns the canonical short memos ("TP-XXXXXXXX") a comment could
// be naming, best guess first. The comment may have any text around the code,
// the "TP" prefix may be missing, and the code may be split by spaces, dashes
// or underscores. Because the surrounding words merge into the squeezed text,
// every 8-character window is a candidate; windows that start right after a
// "TP" come first, and a window that contains a character outside the alphabet
// is skipped. The caller looks each one up; a wrong candidate matches no top-up.
func Candidates(comment string) []string {
	n := Normalize(comment)
	valid := func(w string) bool {
		for i := 0; i < len(w); i++ {
			if strings.IndexByte(store.MemoAlphabet, w[i]) < 0 {
				return false
			}
		}
		return true
	}
	var out []string
	seen := map[string]bool{}
	add := func(i int) {
		if i < 0 || i+store.MemoLen > len(n) {
			return
		}
		w := n[i : i+store.MemoLen]
		if !valid(w) || seen[w] || len(out) >= maxCandidates {
			return
		}
		seen[w] = true
		out = append(out, "TP-"+w)
	}
	for i := 0; i+2 <= len(n); i++ {
		if n[i:i+2] == "TP" {
			add(i + 2)
		}
	}
	for i := 0; i+store.MemoLen <= len(n); i++ {
		add(i)
	}
	return out
}
