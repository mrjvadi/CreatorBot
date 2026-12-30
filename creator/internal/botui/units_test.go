package botui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFormatMoney(t *testing.T) {
	for _, c := range []struct {
		a    string
		m    int64
		want string
	}{
		{"TON", 2_000_000_000, "2 TON"}, {"TON", 1_500_000_000, "1.5 TON"}, {"TON", 1, "0.000000001 TON"},
		{"TON", 0, "0 TON"}, {"TON", -1_000_000_000, "-1 TON"}, {"XYZ", 7, "7 XYZ"},
		{"TON", 1_234_567_000_000, "1,234.567 TON"}, {"CREDIT", 3_000_000_000, "3 اعتبار داخلی"},
	} {
		if got := FormatMoney(c.a, c.m); got != c.want {
			t.Errorf("%s %d = %q, want %q", c.a, c.m, got, c.want)
		}
	}
}

func TestTermWords(t *testing.T) {
	for d, want := range map[int]string{0: "بدون محدودیت زمانی", 7: "7 روز", 30: "1 ماه", 90: "3 ماه", 45: "45 روز", 365: "1 سال"} {
		if got := termWords(d); got != want {
			t.Errorf("%d = %q, want %q", d, got, want)
		}
	}
}

func TestSealRoundTripAndBinding(t *testing.T) {
	s, _ := newSealer("secret")
	a, _ := s.seal(rentedTok, "1|p")
	b, _ := s.seal(rentedTok, "1|p")
	if a == b || strings.Contains(a, "AAFake") {
		t.Fatal("sealing must be randomised and opaque")
	}
	if got, err := s.open(a, "1|p"); err != nil || got != rentedTok {
		t.Fatal(err)
	}
	if _, err := s.open(a, "2|p"); err == nil {
		t.Fatal("sealed value opened for another user")
	}
	if _, err := s.open(a, "1|q"); err == nil {
		t.Fatal("sealed value opened for another plan")
	}
	other, _ := newSealer("other")
	if _, err := other.open(a, "1|p"); err == nil {
		t.Fatal("opened with another key")
	}
	if _, err := newSealer(""); err == nil {
		t.Fatal("empty secret must be refused")
	}
}

func TestTelegramCheckerAndErrorsCarryNoToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/bot"+rentedTok+"/"):
			w.Write([]byte(`{"ok":true,"result":{"id":123456789,"is_bot":true,"first_name":"Files","username":"files_bot"}}`))
		case strings.Contains(r.URL.Path, "500"):
			w.WriteHeader(500)
			w.Write([]byte("boom"))
		default:
			w.WriteHeader(401)
			w.Write([]byte(`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
		}
	}))
	defer srv.Close()
	c := TelegramChecker{Base: srv.URL}
	me, err := c.Check(context.Background(), " "+rentedTok+"\n")
	if err != nil || me.Username != "files_bot" || me.Title != "Files" {
		t.Fatalf("%+v %v", me, err)
	}
	if _, err := c.Check(context.Background(), "123456789:AAWrongTokenButTheRightShape_0123456789"); !errors.Is(err, ErrBadToken) {
		t.Fatalf("%v", err)
	}
	if _, err := c.Check(context.Background(), "nonsense"); !errors.Is(err, ErrBadToken) {
		t.Fatal(err)
	}
	down := TelegramChecker{Base: "http://127.0.0.1:1"}
	_, err = down.Check(context.Background(), rentedTok)
	if err == nil || errors.Is(err, ErrBadToken) || strings.Contains(err.Error(), "AAFake") {
		t.Fatalf("an unreachable Telegram is not a bad token, and must not leak it: %v", err)
	}
}
