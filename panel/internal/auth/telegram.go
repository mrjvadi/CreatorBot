// Package auth verifies Telegram's Login Widget.
//
// The widget sends the user's id and profile fields plus a hash: HMAC-SHA256
// of the fields, keyed by SHA-256 of the *hub's* bot token. Anyone can send
// those fields; only Telegram can produce the hash, because only Telegram and
// this hub know the token. So a valid hash means Telegram vouches that the
// person holding this browser is that Telegram account.
//
// Two things the check must not skip: auth_date, or an old login can be
// replayed forever; and the exact field set Telegram signed, or a field the
// attacker adds is silently trusted.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Why a widget login was refused, for the monitoring reason list
// (LAW-MONITOR-02). The messages stay the same for the log.
var (
	ErrNoHash       = errors.New("auth: no hash")
	ErrBadSignature = errors.New("auth: hash does not verify")
	ErrExpired      = errors.New("auth: login is too old or from the future")
	ErrBadID        = errors.New("auth: id is not a number")
)

// MaxAge is how old a widget login may be. Telegram signs auth_date; the
// widget is normally used within seconds.
const MaxAge = 10 * time.Minute

// Login is what Telegram vouched for.
type Login struct {
	TelegramID int64
	FirstName  string
	Username   string
	AuthDate   time.Time
}

// Verify checks the widget's query parameters against the bot token.
func Verify(botToken string, q url.Values, now time.Time) (Login, error) {
	hash := q.Get("hash")
	if hash == "" {
		return Login{}, ErrNoHash
	}

	// data-check-string: every field except hash, sorted, "k=v" joined by \n.
	keys := make([]string, 0, len(q))
	for k := range q {
		if k != "hash" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+q.Get(k))
	}
	check := strings.Join(lines, "\n")

	secret := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, secret[:])
	mac.Write([]byte(check))
	want := hex.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(want), []byte(strings.ToLower(hash))) != 1 {
		return Login{}, ErrBadSignature
	}

	ts, err := strconv.ParseInt(q.Get("auth_date"), 10, 64)
	if err != nil {
		return Login{}, ErrBadID
	}
	at := time.Unix(ts, 0)
	if now.Sub(at) > MaxAge || at.After(now.Add(time.Minute)) {
		return Login{}, ErrExpired
	}
	id, err := strconv.ParseInt(q.Get("id"), 10, 64)
	if err != nil || id <= 0 { // LAW-WEBSEC-01: a negative id is never a person
		return Login{}, ErrBadID
	}
	return Login{TelegramID: id, FirstName: q.Get("first_name"), Username: q.Get("username"), AuthDate: at}, nil
}

// Sign produces widget-style parameters for tests: what Telegram would send
// for this user. It lives here, not in a _test file, because the hub's own
// tests in another package need it.
func Sign(botToken string, fields map[string]string) url.Values {
	q := url.Values{}
	keys := make([]string, 0, len(fields))
	for k, v := range fields {
		q.Set(k, v)
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+fields[k])
	}
	secret := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, secret[:])
	mac.Write([]byte(strings.Join(lines, "\n")))
	q.Set("hash", hex.EncodeToString(mac.Sum(nil)))
	return q
}
