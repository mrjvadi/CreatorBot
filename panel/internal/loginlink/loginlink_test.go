package loginlink

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var secret = []byte(strings.Repeat("k", 32))

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newSvc(t *testing.T) (*Service, *clock) {
	t.Helper()
	c := &clock{time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}
	s, err := New(secret, 5*time.Minute, 5, c.now)
	if err != nil {
		t.Fatal(err)
	}
	return s, c
}

func TestRoundTripAndSingleUse(t *testing.T) {
	s, _ := newSvc(t)
	tok, err := s.Issue(42)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(tok, "+/=? &") {
		t.Fatalf("token not URL-safe: %q", tok)
	}
	if id, err := s.Redeem(tok); err != nil || id != 42 {
		t.Fatalf("redeem: %d %v", id, err)
	}
	if _, err := s.Redeem(tok); !errors.Is(err, ErrUsed) {
		t.Fatalf("second redeem: %v", err)
	}
}

func TestExpiry(t *testing.T) {
	s, c := newSvc(t)
	tok, _ := s.Issue(42)
	c.t = c.t.Add(4*time.Minute + 59*time.Second)
	if _, err := s.Redeem(tok); err != nil {
		t.Fatalf("just before expiry: %v", err)
	}
	tok2, _ := s.Issue(42)
	c.t = c.t.Add(5 * time.Minute)
	if _, err := s.Redeem(tok2); !errors.Is(err, ErrExpired) {
		t.Fatalf("at expiry: %v", err)
	}
}

func TestTamperAndWrongKey(t *testing.T) {
	s, _ := newSvc(t)
	tok, _ := s.Issue(42)
	body, mac, _ := strings.Cut(tok, ".")
	flipped := []byte(body)
	flipped[0] ^= 1 // changes the user id bits via base64 char
	for _, bad := range []string{string(flipped) + "." + mac, body + ".AAAA", body, "", ".", "a.b.c", body + "." + mac + "x"} {
		if _, err := s.Redeem(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	other, _ := New([]byte(strings.Repeat("z", 32)), 5*time.Minute, 5, s.now)
	if _, err := other.Redeem(tok); !errors.Is(err, ErrInvalid) {
		t.Fatalf("wrong key: %v", err)
	}
}

func TestClockSkewFutureExpiry(t *testing.T) {
	s, c := newSvc(t)
	tok, _ := s.Issue(42)
	// a replica whose clock is 10 minutes behind sees an expiry beyond ttl+skew
	c.t = c.t.Add(-10 * time.Minute)
	if _, err := s.Redeem(tok); !errors.Is(err, ErrInvalid) {
		t.Fatalf("far-future expiry: %v", err)
	}
	// a replica 30s behind is tolerated
	c.t = c.t.Add(10*time.Minute - 30*time.Second)
	if _, err := s.Redeem(tok); err != nil {
		t.Fatalf("small skew: %v", err)
	}
}

func TestRateLimit(t *testing.T) {
	s, c := newSvc(t)
	for i := 0; i < 5; i++ {
		if _, err := s.Issue(7); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Issue(7); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("6th: %v", err)
	}
	if _, err := s.Issue(8); err != nil {
		t.Fatalf("other user: %v", err)
	}
	c.t = c.t.Add(61 * time.Second)
	if _, err := s.Issue(7); err != nil {
		t.Fatalf("after a minute: %v", err)
	}
}

func TestUsedNoncesSwept(t *testing.T) {
	s, c := newSvc(t)
	tok, _ := s.Issue(1)
	s.Redeem(tok)
	c.t = c.t.Add(10 * time.Minute)
	tok2, _ := s.Issue(1)
	s.Redeem(tok2)
	if len(s.used) != 1 {
		t.Fatalf("used nonces not swept: %d", len(s.used))
	}
}
