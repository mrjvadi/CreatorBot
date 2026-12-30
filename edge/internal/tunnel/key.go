package tunnel

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Key is a WireGuard private key. It never leaves the machine that made it:
// it has no String method on purpose.
type Key struct{ k *ecdh.PrivateKey }

// Public is the base64 public key, the only part that is ever shown.
func (k Key) Public() string { return base64.StdEncoding.EncodeToString(k.k.PublicKey().Bytes()) }

func (k Key) hex() string { return hex.EncodeToString(k.k.Bytes()) }

// publicHex turns a base64 public key into the form the device wants.
func publicHex(b64 string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) != 32 {
		return "", fmt.Errorf("tunnel: not a public key")
	}
	return hex.EncodeToString(raw), nil
}

// ValidPublicKey reports whether s has the form of a public key.
func ValidPublicKey(s string) bool {
	_, err := publicHex(s)
	return err == nil
}

// LoadOrCreateKey reads the key in path, making it on first use (mode 0600).
func LoadOrCreateKey(path string) (Key, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return createKey(path)
	}
	if err != nil {
		return Key{}, fmt.Errorf("tunnel: read key: %w", err)
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return Key{}, fmt.Errorf("tunnel: %s does not hold a key", path)
	}
	k, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		return Key{}, fmt.Errorf("tunnel: %s does not hold a key", path)
	}
	return Key{k}, nil
}

func createKey(path string) (Key, error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return Key{}, fmt.Errorf("tunnel: new key: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Key{}, fmt.Errorf("tunnel: key directory: %w", err)
	}
	// O_EXCL: two starts at once must not leave one running with a key that
	// is not the one on disk.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // operator configured
	if err != nil {
		return Key{}, fmt.Errorf("tunnel: save key: %w", err)
	}
	_, werr := f.WriteString(base64.StdEncoding.EncodeToString(k.Bytes()) + "\n")
	if err := errors.Join(werr, f.Close()); err != nil {
		return Key{}, fmt.Errorf("tunnel: save key: %w", err)
	}
	return Key{k}, nil
}
