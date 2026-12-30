package payments

import (
	"crypto/rand"
	"encoding/base64"
	"math/big"
)

// token is an unguessable id for a public address.
func token() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// pick is a number in [0, n).
func pick(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic(err) // the system's randomness is gone: nothing can be trusted
	}
	return int(v.Int64())
}
