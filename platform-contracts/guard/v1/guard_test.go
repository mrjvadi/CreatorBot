package guardv1

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var t0 = time.Unix(1_800_000_000, 0)

func keys(m map[uint16]Key) func(uint16) (Key, bool) {
	return func(id uint16) (Key, bool) { k, ok := m[id]; return k, ok }
}

func mk(t *testing.T) (Key, Claims, string) {
	t.Helper()
	k, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	c := Claims{KeyID: 7, Expires: t0.Add(DefaultTTL), UserID: 123456789, Target: "@MyUploader_bot", Slug: "abc-1_x"}
	p, err := Sign(k, c)
	if err != nil {
		t.Fatal(err)
	}
	return k, c, p
}

func TestRoundTripAndAlphabet(t *testing.T) {
	k, c, p := mk(t)
	if len(p) > MaxPayload || !strings.HasPrefix(p, Prefix) {
		t.Fatalf("payload %q", p)
	}
	for _, r := range p {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			t.Fatalf("bad char %q", r)
		}
	}
	got, err := Verify(p, keys(map[uint16]Key{7: k}), t0, c.UserID, "myuploader_bot")
	if err != nil || got.Slug != c.Slug || got.KeyID != 7 || got.Nonce == "" || !got.Expires.Equal(c.Expires) {
		t.Fatalf("%+v %v", got, err)
	}
	h, err := Parse(p)
	if err != nil || h.KeyID != 7 || h.Slug != c.Slug {
		t.Fatalf("%+v %v", h, err)
	}
}

func TestVerifyErrors(t *testing.T) {
	k, c, p := mk(t)
	other, _ := NewKey()
	ks := keys(map[uint16]Key{7: k})
	flip := p[:len(p)-1] + "z"
	cases := []struct {
		name    string
		payload string
		keys    func(uint16) (Key, bool)
		now     time.Time
		user    int64
		target  string
		want    error
	}{
		{"ok-edge", p, ks, c.Expires.Add(-time.Second), c.UserID, "myuploader_bot", nil},
		{"expired", p, ks, c.Expires, c.UserID, "myuploader_bot", ErrExpired},
		{"other user", p, ks, t0, c.UserID + 1, "myuploader_bot", ErrBadSignature},
		{"zero user", p, ks, t0, 0, "myuploader_bot", ErrBadSignature},
		{"other target", p, ks, t0, c.UserID, "another_bot", ErrBadSignature},
		{"other key", p, keys(map[uint16]Key{7: other}), t0, c.UserID, "myuploader_bot", ErrBadSignature},
		{"unknown key", p, keys(nil), t0, c.UserID, "myuploader_bot", ErrUnknownKey},
		{"tampered slug", flip, ks, t0, c.UserID, "myuploader_bot", ErrBadSignature},
		{"empty", "", ks, t0, 1, "x", ErrMalformed},
		{"prefix only", "GT1", ks, t0, 1, "x", ErrMalformed},
		{"lower prefix", strings.ToLower(Prefix) + p[3:], ks, t0, 1, "x", ErrMalformed},
		{"bad slug char", p[:len(p)-1] + "!", ks, t0, 1, "x", ErrMalformed},
		{"upper slug", p[:len(p)-1] + "Z", ks, t0, 1, "x", ErrMalformed},
		{"too long", p + strings.Repeat("a", 60), ks, t0, 1, "x", ErrMalformed},
		{"bad head", "GT1!!!!!!!!" + p[11:], ks, t0, 1, "x", ErrMalformed},
	}
	for _, tc := range cases {
		_, err := Verify(tc.payload, tc.keys, tc.now, tc.user, tc.target)
		if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
			t.Errorf("%s: got %v want %v", tc.name, err, tc.want)
		}
	}
}

func TestForgedExpiredIsBadSignature(t *testing.T) {
	k, c, p := mk(t)
	_ = k
	other, _ := NewKey()
	_, err := Verify(p, keys(map[uint16]Key{7: other}), c.Expires.Add(time.Hour), c.UserID, "myuploader_bot")
	if !errors.Is(err, ErrBadSignature) {
		t.Fatal(err)
	}
}

func TestSignRefuses(t *testing.T) {
	k, c, _ := mk(t)
	long := c
	long.Slug = strings.Repeat("a", MaxSlug+1)
	if _, err := Sign(k, long); !errors.Is(err, ErrSlugTooLong) {
		t.Fatal(err)
	}
	max := c
	max.Slug = strings.Repeat("a", MaxSlug)
	p, err := Sign(k, max)
	if err != nil || len(p) != MaxPayload {
		t.Fatalf("%d %v", len(p), err)
	}
	for _, bad := range []func(*Claims){
		func(c *Claims) { c.Slug = "" }, func(c *Claims) { c.Slug = "ABC" }, func(c *Claims) { c.UserID = 0 },
		func(c *Claims) { c.Target = " @ " }, func(c *Claims) { c.Expires = time.Time{} },
	} {
		x := c
		bad(&x)
		if _, err := Sign(k, x); !errors.Is(err, ErrBadClaims) {
			t.Errorf("%+v: %v", x, err)
		}
	}
	if MaxSlug != 37 {
		t.Fatal(MaxSlug)
	}
}

func TestNonceDiffers(t *testing.T) {
	k, c, p1 := mk(t)
	c2 := c
	c2.Expires = c.Expires.Add(time.Second)
	p2, _ := Sign(k, c2)
	if p1 == p2 {
		t.Fatal("same")
	}
}

func TestPairing(t *testing.T) {
	k, _ := NewKey()
	p := Pairing{Guardian: "My_Guard_bot", KeyID: 65535, Key: k}
	s := p.Encode()
	got, err := ParsePairing("  " + s + "\n")
	if err != nil || got.Guardian != "my_guard_bot" || got.KeyID != 65535 || got.Key != k {
		t.Fatalf("%+v %v", got, err)
	}
	last := "0"
	if strings.HasSuffix(s, last) {
		last = "1"
	}
	bad := []string{"", "GP1", s[:len(s)-1] + last, strings.Replace(s, "GP1", "GP2", 1), s + ".x",
		strings.Replace(s, ".65535.", ".70000.", 1), "GP1.ab.1.AAAA.00000000"}
	for _, b := range bad {
		if _, err := ParsePairing(b); !errors.Is(err, ErrBadPairing) {
			t.Errorf("%q: %v", b, err)
		}
	}
}

func FuzzVerify(f *testing.F) {
	k, _, p := func() (Key, Claims, string) {
		k, _ := NewKey()
		c := Claims{KeyID: 1, Expires: t0.Add(time.Hour), UserID: 5, Target: "abcde", Slug: "x"}
		p, _ := Sign(k, c)
		return k, c, p
	}()
	f.Add(p)
	f.Add("GT1")
	f.Add("")
	f.Fuzz(func(t *testing.T, s string) {
		_, err := Verify(s, func(uint16) (Key, bool) { return k, true }, t0, 5, "abcde")
		if err == nil && s != p {
			t.Fatalf("accepted foreign payload %q", s)
		}
		_, _ = Parse(s)
		_, _ = ParsePairing(s)
	})
}
