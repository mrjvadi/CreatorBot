package auth

import (
	"strconv"
	"testing"
	"time"
)

const token = "42:TOKEN"

func TestVerifyAcceptsWhatTelegramSigns(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	q := Sign(token, map[string]string{"id": "77", "first_name": "Ali", "username": "ali", "auth_date": strconv.FormatInt(now.Unix(), 10)})
	l, err := Verify(token, q, now.Add(time.Minute))
	if err != nil || l.TelegramID != 77 || l.Username != "ali" || l.FirstName != "Ali" {
		t.Fatalf("%v %+v", err, l)
	}
	// Telegram sends the hash lower-case; upper-case must still verify.
	q.Set("hash", stringsUpper(q.Get("hash")))
	if _, err := Verify(token, q, now); err != nil {
		t.Fatal(err)
	}
}

func stringsUpper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'f' {
			b[i] = c - 32
		}
	}
	return string(b)
}

func TestVerifyRejects(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	fresh := func() map[string]string {
		return map[string]string{"id": "77", "auth_date": strconv.FormatInt(now.Unix(), 10)}
	}
	cases := map[string]func() (string, map[string]string, time.Time){
		"wrong token": func() (string, map[string]string, time.Time) { return "other", fresh(), now },
		"too old":     func() (string, map[string]string, time.Time) { return token, fresh(), now.Add(MaxAge + time.Second) },
		"future":      func() (string, map[string]string, time.Time) { return token, fresh(), now.Add(-2 * time.Minute) },
		"no id": func() (string, map[string]string, time.Time) {
			return token, map[string]string{"auth_date": "1800000000"}, now
		},
		"zero id": func() (string, map[string]string, time.Time) { f := fresh(); f["id"] = "0"; return token, f, now },
		"bad auth_date": func() (string, map[string]string, time.Time) {
			f := fresh()
			f["auth_date"] = "x"
			return token, f, now
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			tok, fields, at := c()
			q := Sign(token, fields)
			if _, err := Verify(tok, q, at); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	// Any field changed after signing.
	q := Sign(token, fresh())
	q.Set("id", "78")
	if _, err := Verify(token, q, now); err == nil {
		t.Fatal("tampered id accepted")
	}
	q = Sign(token, fresh())
	q.Set("extra", "1")
	if _, err := Verify(token, q, now); err == nil {
		t.Fatal("added field accepted")
	}
	q = Sign(token, fresh())
	q.Del("hash")
	if _, err := Verify(token, q, now); err == nil {
		t.Fatal("no hash accepted")
	}
}
