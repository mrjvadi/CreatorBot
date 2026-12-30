package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"fmt"
	"io"
)

// Renters' settings (the bot token among them) are sealed with AES-256-GCM
// under the store's settings key. No key, no write: a purchase that carries
// settings is refused rather than stored in the clear (G-32). The nonce is
// prepended; the purchase id is bound as additional data, so a ciphertext
// moved to another row does not open.

func (s *Store) seal(purchaseID string, plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, nil
	}
	if s.settingsKey == nil {
		return nil, fmt.Errorf("store: settings cannot be stored: no settings key is configured")
	}
	block, err := aes.NewCipher(s.settingsKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return append(nonce, gcm.Seal(nil, nonce, plain, []byte(purchaseID))...), nil
}

func (s *Store) open(purchaseID string, sealed []byte) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, nil
	}
	if s.settingsKey == nil {
		return nil, fmt.Errorf("store: settings cannot be read: no settings key is configured")
	}
	block, err := aes.NewCipher(s.settingsKey)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, fmt.Errorf("store: sealed settings are too short")
	}
	plain, err := gcm.Open(nil, sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():], []byte(purchaseID))
	if err != nil {
		return nil, fmt.Errorf("store: settings do not open: %w", err)
	}
	return plain, nil
}
