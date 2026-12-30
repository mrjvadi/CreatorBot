// Package miniapp is what a product needs to serve a Telegram Mini App to its
// users: checking the launch data Telegram signed, a short session token, the
// guard in front of the API and the static files with their headers. It knows
// nothing about any one product.
//
// https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app
package miniapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxAge is how old launch data may be; Skew how far in the future.
	MaxAge = time.Hour
	Skew   = time.Minute
	// maxLaunch bounds the launch data; Telegram's is far smaller.
	maxLaunch = 8 << 10
)

// Why launch data is refused. Neither says what was wrong with it.
var (
	ErrLaunch = errors.New("miniapp: the launch data is not valid")
	ErrStale  = errors.New("miniapp: the launch data is too old")
)

// User is who opened the app, as Telegram signed it.
type User struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
	Language  string `json:"language_code"`
	IsBot     bool   `json:"is_bot"`
}

// Verify checks initData against the bot's token at now and returns its user.
// A field given twice, a missing hash or user, a bot user and data outside the
// time window are all refused.
func Verify(initData, botToken string, now time.Time) (User, error) {
	if botToken == "" || initData == "" || len(initData) > maxLaunch {
		return User{}, ErrLaunch
	}
	fields, ok := genuine(initData, botToken)
	if !ok {
		return User{}, ErrLaunch
	}
	at, err := strconv.ParseInt(fields.Get("auth_date"), 10, 64)
	if err != nil {
		return User{}, ErrLaunch
	}
	if age := now.Sub(time.Unix(at, 0)); age > MaxAge || age < -Skew {
		return User{}, ErrStale
	}
	var u User
	if err := json.Unmarshal([]byte(fields.Get("user")), &u); err != nil || u.ID <= 0 || u.IsBot {
		return User{}, ErrLaunch
	}
	return u, nil
}

// genuine reads the fields of initData, each given once, under a true hash.
func genuine(initData, botToken string) (url.Values, bool) {
	fields, err := url.ParseQuery(initData)
	if err != nil {
		return nil, false
	}
	for _, v := range fields {
		if len(v) != 1 {
			return nil, false
		}
	}
	return fields, signed(fields, botToken)
}

// signed compares the hash, in constant time, with the one of every other
// field under the key derived from the token.
func signed(fields url.Values, botToken string) bool {
	given, err := hex.DecodeString(fields.Get("hash"))
	if err != nil || len(given) != sha256.Size {
		return false
	}
	lines := make([]string, 0, len(fields))
	for k, v := range fields {
		if k != "hash" {
			lines = append(lines, k+"="+v[0])
		}
	}
	slices.Sort(lines)
	secret := mac([]byte("WebAppData"), botToken)
	return hmac.Equal(given, mac(secret, strings.Join(lines, "\n")))
}

func mac(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(data))
	return h.Sum(nil)
}
