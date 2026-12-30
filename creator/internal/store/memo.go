package store

import (
	"crypto/rand"
	"strings"
)

// MemoAlphabet is Crockford base32: no I, L, O, U, so a person copying the code
// by eye cannot confuse characters, and the canonical form is unique.
const MemoAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// MemoLen is the number of code characters after "TP-" (8 x 5 bits = 40 bits).
const MemoLen = 8

const memoAttempts = 6

// newMemo makes a payer-facing memo: "TP-" and 8 random Crockford characters,
// from crypto/rand. Uniqueness is the database's job (index topups_memo).
func newMemo() string {
	var b [MemoLen]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("store: crypto/rand failed: " + err.Error()) // no safe fallback exists
	}
	var sb strings.Builder
	sb.WriteString("TP-")
	for _, x := range b {
		sb.WriteByte(MemoAlphabet[x&31]) // 256 is a multiple of 32: no bias
	}
	return sb.String()
}
