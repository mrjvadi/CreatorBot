package botui

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
)

// sealer encrypts the one secret the bot has to carry between two Telegram
// updates: the rented bot's token, from the message that carries it to the
// press of the confirm button. AES-256-GCM, key derived from the platform's
// master secret under its own label, so every replica can open what another
// sealed and nothing new has to be configured. The additional data binds a
// sealed value to the user and plan it was made for.
type sealer struct{ aead cipher.AEAD }

func newSealer(masterSecret string) (*sealer, error) {
	if masterSecret == "" {
		return nil, errors.New("botui: a master secret is required to seal tokens")
	}
	mac := hmac.New(sha256.New, []byte(masterSecret))
	mac.Write([]byte("creatorbot/rented-bot-token/v1"))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &sealer{aead: g}, nil
}

func (s *sealer) seal(plain, aad string) (string, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := s.aead.Seal(nonce, nonce, []byte(plain), []byte(aad))
	return base64.RawURLEncoding.EncodeToString(out), nil
}

var errUnseal = errors.New("botui: sealed value is not valid")

func (s *sealer) open(sealed, aad string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil || len(raw) < s.aead.NonceSize() {
		return "", errUnseal
	}
	n := s.aead.NonceSize()
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], []byte(aad))
	if err != nil {
		return "", errUnseal
	}
	return string(plain), nil
}
