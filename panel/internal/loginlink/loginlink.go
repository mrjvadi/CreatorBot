// Package loginlink is the login fallback for when the Telegram Login Widget
// does not work in a person's browser: the hub bot sends a one-time link.
//
// A token binds three things: the Telegram id the bot saw in a private
// message (Telegram guarantees from.id there), an expiry, and a random nonce.
// It is MAC'd with a key derived from SESSION_SECRET under its own label, so
// a login-link token can never be a session cookie or the reverse.
//
// Token format (URL-safe, no padding):
//
//	base64url(uid:8 BE | exp:8 BE unix | nonce:16) "." base64url(HMAC-SHA256)
//
// Single use is enforced by remembering consumed nonces until they expire.
// That memory is per process: with several replicas a link may be redeemed
// once per replica within its TTL. That is accepted; the link is short-lived,
// bound to one account, and sent only to that account's private chat.
package loginlink

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"sync"
	"time"
)

// DefaultTTL is how long a link lives.
const DefaultTTL = 5 * time.Minute

// DefaultPerMinute is how many links one person may ask for per minute.
const DefaultPerMinute = 5

// Errors Redeem returns; the hub maps them to stable ?error= codes.
var (
	ErrInvalid     = errors.New("loginlink: invalid")
	ErrExpired     = errors.New("loginlink: expired")
	ErrUsed        = errors.New("loginlink: already used")
	ErrRateLimited = errors.New("loginlink: too many links requested")
)

// maxSkew is how far in the future an expiry may sit beyond TTL before the
// token is rejected as forged-looking (clock skew between replicas).
const maxSkew = time.Minute

const bodyLen = 8 + 8 + 16

// Service makes and redeems links.
type Service struct {
	key       []byte
	ttl       time.Duration
	perMinute int
	now       func() time.Time

	mu    sync.Mutex
	used  map[[16]byte]time.Time // nonce -> expiry
	asked map[int64][]time.Time  // uid -> request times within the last minute
}

// New derives the MAC key from the session secret (HKDF, distinct label).
func New(sessionSecret []byte, ttl time.Duration, perMinute int, now func() time.Time) (*Service, error) {
	key, err := hkdf.Key(sha256.New, sessionSecret, nil, "panel/v1 login-link mac", 32)
	if err != nil {
		return nil, err
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if perMinute <= 0 {
		perMinute = DefaultPerMinute
	}
	if now == nil {
		now = time.Now
	}
	return &Service{key: key, ttl: ttl, perMinute: perMinute, now: now,
		used: map[[16]byte]time.Time{}, asked: map[int64][]time.Time{}}, nil
}

func (s *Service) mac(body []byte) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write(body)
	return m.Sum(nil)
}

// Issue returns a new token for the user, or ErrRateLimited.
func (s *Service) Issue(uid int64) (string, error) {
	now := s.now()
	s.mu.Lock()
	recent := s.asked[uid][:0:0]
	for _, t := range s.asked[uid] {
		if now.Sub(t) < time.Minute {
			recent = append(recent, t)
		}
	}
	if len(recent) >= s.perMinute {
		s.asked[uid] = recent
		s.mu.Unlock()
		return "", ErrRateLimited
	}
	s.asked[uid] = append(recent, now)
	if len(s.asked) > 4096 { // drop idle users
		for id, ts := range s.asked {
			if len(ts) == 0 || now.Sub(ts[len(ts)-1]) >= time.Minute {
				delete(s.asked, id)
			}
		}
	}
	s.mu.Unlock()

	body := make([]byte, bodyLen)
	binary.BigEndian.PutUint64(body[0:], uint64(uid))
	binary.BigEndian.PutUint64(body[8:], uint64(now.Add(s.ttl).Unix()))
	if _, err := rand.Read(body[16:]); err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(body) + "." + enc.EncodeToString(s.mac(body)), nil
}

// Redeem verifies the token and consumes it. It returns the Telegram id.
func (s *Service) Redeem(token string) (int64, error) {
	enc := base64.RawURLEncoding
	var bodyS, macS string
	for i := 0; i < len(token); i++ {
		if token[i] == '.' {
			bodyS, macS = token[:i], token[i+1:]
			break
		}
	}
	body, err1 := enc.DecodeString(bodyS)
	got, err2 := enc.DecodeString(macS)
	if err1 != nil || err2 != nil || len(body) != bodyLen || !hmac.Equal(got, s.mac(body)) {
		return 0, ErrInvalid
	}
	uid := int64(binary.BigEndian.Uint64(body[0:]))
	exp := time.Unix(int64(binary.BigEndian.Uint64(body[8:])), 0)
	now := s.now()
	if uid <= 0 || exp.After(now.Add(s.ttl+maxSkew)) {
		return 0, ErrInvalid
	}
	if !now.Before(exp) {
		return 0, ErrExpired
	}
	var nonce [16]byte
	copy(nonce[:], body[16:])

	s.mu.Lock()
	defer s.mu.Unlock()
	for n, e := range s.used { // sweep
		if !now.Before(e) {
			delete(s.used, n)
		}
	}
	if _, dup := s.used[nonce]; dup {
		return 0, ErrUsed
	}
	s.used[nonce] = exp
	return uid, nil
}
