// Package trackcode turns a database row number into the short code people
// see. A row number tells a customer how many others there are; the code does
// not, is the same every time, never repeats inside one Space, and needs no
// column: Row turns it back.
//
// It hides the number, it does not protect the row: whoever looks one up must
// still check that the caller may see it.
package trackcode

import (
	"crypto/sha256"
	"encoding/binary"
	"strings"
)

// alphabet has 32 letters, without the ones people mix up (0 O 1 I).
const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

const (
	// Len is the length of a code for the first 2^30 rows. Later rows get a
	// longer one.
	Len = 6

	letterBits = 5
	bodyBits   = Len * letterBits
	halfBits   = bodyBits / 2
	halfMask   = 1<<halfBits - 1
	bodyMask   = 1<<bodyBits - 1
	rounds     = 4
	maxLen     = 12 // 60 bits: always inside an int64
)

// Space is one set of codes: the same row has another code in another Space.
type Space struct{ keys [rounds]uint32 }

// New makes the Space of a name, such as "vpn:payment:" and the instance.
func New(name string) Space {
	sum := sha256.Sum256([]byte("trackcode:" + name))
	var s Space
	for i := range s.keys {
		s.keys[i] = binary.BigEndian.Uint32(sum[4*i:])
	}
	return s
}

// mix is the round function of the Feistel network over the 30 bits of a code.
func (s Space) mix(half uint64, round int) uint64 {
	var in [12]byte
	binary.BigEndian.PutUint32(in[:4], s.keys[round])
	binary.BigEndian.PutUint64(in[4:], half&halfMask)
	sum := sha256.Sum256(in[:])
	return uint64(binary.BigEndian.Uint32(sum[:4])) & halfMask
}

// Code is the code of a row; "" for a number that is not a row's.
func (s Space) Code(row int64) string {
	if row <= 0 || row >= 1<<(maxLen*letterBits) {
		return ""
	}
	left, right := uint64(row)>>halfBits&halfMask, uint64(row)&halfMask
	for i := range rounds {
		left, right = right, left^s.mix(right, i)
	}
	v := uint64(row)&^bodyMask | left<<halfBits | right
	var out [maxLen]byte
	at := maxLen
	for n := 0; n < Len || v > 0; n++ {
		at--
		out[at] = alphabet[v&31]
		v >>= letterBits
	}
	return string(out[at:])
}

// Row is the row a typed code stands for. Case, spaces, dashes and a leading
// «#» do not matter. ok is false for anything that is not a code.
func (s Space) Row(typed string) (row int64, ok bool) {
	typed = strings.NewReplacer(" ", "", "-", "", "#", "").Replace(strings.ToUpper(typed))
	if len(typed) < Len || len(typed) > maxLen {
		return 0, false
	}
	var v uint64
	for i := range len(typed) {
		d := strings.IndexByte(alphabet, typed[i])
		if d < 0 {
			return 0, false
		}
		v = v<<letterBits | uint64(d)
	}
	left, right := v>>halfBits&halfMask, v&halfMask
	for i := rounds - 1; i >= 0; i-- {
		left, right = right^s.mix(left, i), left
	}
	row = int64(v&^bodyMask | left<<halfBits | right) //nolint:gosec // at most maxLen letters: 60 bits
	return row, row > 0
}
