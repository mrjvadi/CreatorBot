// Package secretbox encrypts a renter's secrets at rest with AES-256-GCM.
// The key comes from the host's environment, never from the database or the
// renter. Without a key every Seal is REFUSED: there is no plaintext
// fallback.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// ErrNoKey is returned by every operation on a Box that has no usable key.
var ErrNoKey = errors.New("secretbox: no encryption key is configured")

// Box seals and opens secrets. The zero value and a nil *Box have no key.
type Box struct{ aead cipher.AEAD }

// New builds a Box from a 64-hex-character key.
func New(keyHex string) (*Box, error) {
	key, err := hex.DecodeString(strings.TrimSpace(keyHex))
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("secretbox: the key must be 64 hex characters (32 bytes)")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secretbox: %w", err)
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secretbox: %w", err)
	}
	return &Box{aead: g}, nil
}

// FromEnv reads the host variable envName: 64 hex characters (32 bytes). An unset variable gives a keyless Box and no error
// (the product runs; only secret writes are refused); a malformed one is an
// error, because that is a misconfiguration to fix, not to ignore.
func FromEnv(envName string) (*Box, error) {
	v := strings.TrimSpace(os.Getenv(envName))
	if v == "" {
		return &Box{}, nil
	}
	return New(v)
}

// Available reports whether a key is configured.
func (b *Box) Available() bool { return b != nil && b.aead != nil }

// Seal encrypts plaintext. aad binds the ciphertext to its place (instance and
// method), so a row copied elsewhere does not open.
func (b *Box) Seal(plaintext, aad string) ([]byte, error) {
	if !b.Available() {
		return nil, ErrNoKey
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("secretbox: nonce: %w", err)
	}
	return b.aead.Seal(nonce, nonce, []byte(plaintext), []byte(aad)), nil
}

// Open decrypts what Seal produced.
func (b *Box) Open(ct []byte, aad string) (string, error) {
	if !b.Available() {
		return "", ErrNoKey
	}
	n := b.aead.NonceSize()
	if len(ct) < n {
		return "", errors.New("secretbox: ciphertext too short")
	}
	pt, err := b.aead.Open(nil, ct[:n], ct[n:], []byte(aad))
	if err != nil {
		return "", errors.New("secretbox: cannot open (wrong key or moved row)")
	}
	return string(pt), nil
}
