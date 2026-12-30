package botui

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/mrjvadi/platform-sdk-go/redisx"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

func TestPanelAuthenticationLinks(t *testing.T) {
	redisURL := os.Getenv("PANEL_AUTH_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("set PANEL_AUTH_TEST_REDIS_URL to an isolated Redis test database")
	}
	store, err := redisx.Open(context.Background(), redisURL, "panel-auth-test:"+rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := newHarnessWithPanelAuth(t, store)
	ctx := context.Background()

	checkLink := func(label, purpose string) {
		t.Helper()
		link, err := url.Parse(h.mustBtn(label).URL)
		if err != nil || link.Scheme != "https" || link.Host != "panel.example" || link.Path != "/login" || link.RawQuery != "" {
			t.Fatal("expected a token in the HTTPS login page's fragment")
		}
		hash, err := url.ParseQuery(link.Fragment)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := base64.RawURLEncoding.Strict().DecodeString(hash.Get(purpose))
		if err != nil || len(raw) != 32 {
			t.Fatal("expected a 32-byte token for " + purpose)
		}
		digest := sha256.Sum256(raw)
		got, err := store.GetDel(ctx, "link:"+purpose+":"+hex.EncodeToString(digest[:]))
		if err != nil || got != "100" {
			t.Fatalf("panel could not redeem Telegram sender ID: %q, %v", got, err)
		}
	}

	h.upd++
	h.tg.push(tg.Update{UpdateID: h.upd, Message: &tg.Message{MessageID: 100, Text: "/panel_login",
		From: &tg.User{ID: 100}, Chat: tg.Chat{ID: -1, Type: "group"}}})
	h.settle()
	if h.tg.count() != 0 {
		t.Fatal("the bot replied to a group login request")
	}

	h.say(100, "/start panel_login")
	checkLink("ورود به پنل", "login")
	h.say(100, "/panel_password 200")
	checkLink("تنظیم رمز پنل", "enroll")
	for range 3 {
		h.say(100, "/panel_login")
		checkLink("ورود به پنل", "login")
	}
	h.say(100, "/panel_login")
	txt, _ := h.screen()
	if !strings.Contains(txt, "یک دقیقه صبر کنید") {
		t.Fatalf("issuance limit was not enforced: %s", txt)
	}
}
