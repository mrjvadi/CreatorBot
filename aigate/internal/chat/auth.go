package chat

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/aigate/internal/platform"
	"github.com/mrjvadi/aigate/internal/store"
)

const keyBytes = 32

func hashKey(key string) []byte {
	h := sha256.Sum256([]byte(key))
	return h[:]
}

func newInstanceKey() (string, error) {
	b := make([]byte, keyBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("instance key: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// authenticate proves the request comes from the bot it names. An unknown
// instance and a wrong key answer the same.
func (s *Service) authenticate(ctx context.Context, a aiv1.InstanceAuth) (store.Instance, error) {
	row, err := s.Store.Instance(ctx, a.Instance)
	if errors.Is(err, store.ErrNotFound) {
		return row, badKey()
	}
	if err != nil {
		return row, err
	}
	if subtle.ConstantTimeCompare(row.KeyHash, hashKey(a.InstanceKey)) != 1 {
		return row, badKey()
	}
	return row, nil
}

// owner asks creator who pays for an authenticated bot.
func (s *Service) owner(ctx context.Context, instance string) (string, error) {
	in, err := s.Creator.Instance(ctx, instance, "")
	switch {
	case errors.Is(err, platform.ErrNotOwned):
		return "", badKey()
	case err != nil:
		s.Log.Warn("creator did not answer", "err", err)
		return "", later(aiv1.ReasonCreatorUnavailable)
	case !in.Running:
		return "", denied(aiv1.ReasonInstanceNotRunning)
	}
	return in.Owner, nil
}

// owned checks that the signed-in user owns the instance.
func (s *Service) owned(ctx context.Context, o aiv1.Owner) error {
	_, err := s.Creator.Instance(ctx, o.Instance, o.User)
	switch {
	case errors.Is(err, platform.ErrNotOwned):
		return errorsv1.New(errorsv1.CodeNotFound, "no such instance")
	case err != nil:
		s.Log.Warn("creator did not answer", "err", err)
		return later(aiv1.ReasonCreatorUnavailable)
	}
	return nil
}
