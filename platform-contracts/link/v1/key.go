package linkv1

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
)

// b64 is the one base64 form on the wire: URL-safe, unpadded, no stray bits.
func b64() *base64.Encoding { return base64.RawURLEncoding.Strict() }

// Key is the pairing secret of two bots. Never log it.
type Key [KeySize]byte

// NewKey makes a random key.
func NewKey() (Key, error) {
	var k Key
	if _, err := rand.Read(k[:]); err != nil {
		return Key{}, fmt.Errorf("linkv1: make key: %w", err)
	}
	return k, nil
}

// EncodeKey writes a key as unpadded URL-safe base64 for storage and transfer.
func EncodeKey(k Key) string { return b64().EncodeToString(k[:]) }

// ParseKey reads what EncodeKey wrote, and nothing else.
func ParseKey(s string) (Key, error) {
	raw, err := b64().DecodeString(s)
	if err != nil || len(raw) != KeySize {
		return Key{}, fmt.Errorf("linkv1: not a pairing key")
	}
	var k Key
	copy(k[:], raw)
	return k, nil
}

// String hides the key from any formatter that prints it by accident.
func (Key) String() string { return "linkv1.Key(redacted)" }

// GoString hides the key from %#v.
func (Key) GoString() string { return "linkv1.Key(redacted)" }

// NewNonce makes a random request nonce.
func NewNonce() ([NonceSize]byte, error) {
	var n [NonceSize]byte
	if _, err := rand.Read(n[:]); err != nil {
		return n, fmt.Errorf("linkv1: make nonce: %w", err)
	}
	return n, nil
}
