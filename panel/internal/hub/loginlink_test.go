package hub

import (
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/panel/internal/loginlink"
	"github.com/mrjvadi/panel/internal/session"
)

func linkHarness(t *testing.T) (*harness, *loginlink.Service) {
	t.Helper()
	hs := newHarness(t)
	svc, err := loginlink.New([]byte(strings.Repeat("s", 32)), 5*time.Minute, 5, func() time.Time { return hs.now })
	if err != nil {
		t.Fatal(err)
	}
	hs.h.cfg.Links = svc
	return hs, svc
}

func TestAuthLinkSuccess(t *testing.T) {
	hs, svc := linkHarness(t)
	tok, _ := svc.Issue(100)
	w := hs.do("GET", "/auth/link?t="+tok+"&next=/bots/inst-a/", nil, nil, "")
	if w.Code != 303 || w.Header().Get("Location") != "/bots/inst-a/" {
		t.Fatalf("%d %s", w.Code, w.Header().Get("Location"))
	}
	var got *string
	for _, c := range w.Result().Cookies() {
		if c.Name == session.Name && c.Value != "" {
			v := c.Value
			got = &v
		}
	}
	if got == nil {
		t.Fatal("no session cookie")
	}
	if w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("token page must not leak a referrer")
	}
	// default next, and an unsafe next is dropped
	tok, _ = svc.Issue(100)
	w = hs.do("GET", "/auth/link?t="+tok+"&next=//evil.example", nil, nil, "")
	if w.Header().Get("Location") != "/" {
		t.Fatalf("unsafe next: %s", w.Header().Get("Location"))
	}
}

func TestAuthLinkErrors(t *testing.T) {
	hs, svc := linkHarness(t)
	check := func(path, want string) {
		t.Helper()
		w := hs.do("GET", path, nil, nil, "")
		if w.Code != 303 || w.Header().Get("Location") != "/login?error="+want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Header().Get("Location"))
		}
		for _, c := range w.Result().Cookies() {
			if c.Name == session.Name {
				t.Fatalf("%s: a cookie was set on failure", path)
			}
		}
	}
	tok, _ := svc.Issue(100)
	hs.do("GET", "/auth/link?t="+tok, nil, nil, "")
	check("/auth/link?t="+tok, "link_used")
	check("/auth/link?t=garbage", "link_invalid")
	check("/auth/link", "link_invalid")
	old, _ := svc.Issue(100)
	hs.now = hs.now.Add(6 * time.Minute)
	check("/auth/link?t="+old, "link_expired")
}

func TestAuthLinkDisabledAndConfig(t *testing.T) {
	hs := newHarness(t)
	w := hs.do("GET", "/auth/link?t=x", nil, nil, "")
	if w.Header().Get("Location") != "/login?error=link_invalid" {
		t.Fatalf("disabled: %s", w.Header().Get("Location"))
	}
	if b := hs.do("GET", "/api/config", nil, nil, "").Body.String(); !strings.Contains(b, `"login_link":false`) || strings.Contains(b, "hub_bot_username") {
		t.Fatalf("config off: %s", b)
	}
	hs, _ = linkHarness(t)
	if b := hs.do("GET", "/api/config", nil, nil, "").Body.String(); !strings.Contains(b, `"login_link":true`) || !strings.Contains(b, `"hub_bot_username":"hubbot"`) {
		t.Fatalf("config on: %s", b)
	}
}
