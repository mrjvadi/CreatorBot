package miniapp

import (
	"crypto/hmac"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"time"
)

// SessionLife is how long a session token works.
const SessionLife = 2 * time.Hour

// ErrSession is a token that is missing, forged or over.
var ErrSession = errors.New("miniapp: no valid session")

// Sessions issues and reads the tokens of signed-in users. A token is the
// user and the end of its life, signed; nothing is kept, so it works after a
// restart and on every replica of the same bot.
type Sessions struct {
	key []byte
	now func() time.Time
}

// NewSessions signs with a key derived from the bot's token; now may be nil.
func NewSessions(botToken string, now func() time.Time) (*Sessions, error) {
	if botToken == "" {
		return nil, errors.New("miniapp: a bot token is required")
	}
	if now == nil {
		now = time.Now
	}
	return &Sessions{key: mac([]byte("MiniAppSession"), botToken), now: now}, nil
}

// Issue is a token for user and when it stops working.
func (s *Sessions) Issue(user int64) (string, time.Time) {
	end := s.now().Add(SessionLife).Truncate(time.Second)
	raw := binary.BigEndian.AppendUint64(nil, uint64(user))      //nolint:gosec // the bits are the id
	raw = binary.BigEndian.AppendUint64(raw, uint64(end.Unix())) //nolint:gosec // after 1970
	body := base64.RawURLEncoding.EncodeToString(raw)
	return body + "." + base64.RawURLEncoding.EncodeToString(mac(s.key, body)), end
}

// User is whose token it is.
func (s *Sessions) User(token string) (int64, error) {
	body, sig, ok := strings.Cut(token, ".")
	if !ok || len(token) > 128 {
		return 0, ErrSession
	}
	given, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(given, mac(s.key, body)) {
		return 0, ErrSession
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil || len(raw) != 16 {
		return 0, ErrSession
	}
	end := time.Unix(int64(binary.BigEndian.Uint64(raw[8:])), 0) //nolint:gosec // written by Issue
	if !s.now().Before(end) {
		return 0, ErrSession
	}
	return int64(binary.BigEndian.Uint64(raw[:8])), nil //nolint:gosec // written by Issue
}
