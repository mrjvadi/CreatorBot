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
)

const bob = int64(2002)

const aPublicID = "0f8fad5b-d9cb-469f-a165-70867728950e"

func withPublicID(h *harness, id, pub string) {
	i := h.be.insts[id]
	i.PublicID = pub
	h.be.insts[id] = i
}

// Without PanelAuth the bot's panel button is today's plain link, now named by
// the public uuid; the internal id is nowhere on the screen.
func TestBotPageNamesTheBotByItsPublicID(t *testing.T) {
	h := newHarness(t)
	addInst(h, anInstance, alice)
	withPublicID(h, anInstance, aPublicID)
	h.press(alice, "in:"+anInstance)
	b := h.mustBtn("مدیریت در پنل")
	if b.URL != "https://panel.example/#/bots/"+aPublicID {
		t.Fatalf("link: %q", b.URL)
	}
	txt, bs := h.screen()
	if strings.Contains(txt, "inst:") {
		t.Fatalf("internal id on screen: %s", txt)
	}
	for _, x := range bs {
		if strings.Contains(x.URL, "inst:") {
			t.Fatalf("internal id in link: %s", x.URL)
		}
	}
}

// A creator that has no public ids yet keeps today's link.
func TestBotPageFallsBackToInternalIDWithoutPublicID(t *testing.T) {
	h := newHarness(t)
	addInst(h, anInstance, alice)
	h.press(alice, "in:"+anInstance)
	if b := h.mustBtn("مدیریت در پنل"); !strings.HasPrefix(b.URL, "https://panel.example/#/bots/inst") {
		t.Fatalf("link: %q", b.URL)
	}
}

func TestDeepLinkByPublicID(t *testing.T) {
	h := newHarness(t)
	addInst(h, anInstance, alice)
	withPublicID(h, anInstance, aPublicID)
	h.say(alice, "/start bot_"+aPublicID)
	h.wantText("فروشگاه من")
	h.say(bob, "/start bot_"+aPublicID) // someone else's: not there
	h.wantText("پیدا نشد")
}

func TestPanelEnterLink(t *testing.T) {
	redisURL := os.Getenv("PANEL_AUTH_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("set PANEL_AUTH_TEST_REDIS_URL to an isolated Redis test database")
	}
	ctx := context.Background()
	store, err := redisx.Open(ctx, redisURL, "panel-enter-test:"+rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := newHarnessWithPanelAuth(t, store)
	addInst(h, anInstance, alice)
	withPublicID(h, anInstance, aPublicID)

	h.press(alice, "in:"+anInstance)
	btn := h.mustBtn("مدیریت در پنل")
	if btn.URL != "" || btn.Data == "" {
		t.Fatalf("with PanelAuth the button must mint on press, not carry a link: %+v", btn)
	}
	h.press(alice, btn.Data)
	link := h.mustBtn("ورود مستقیم").URL
	u, err := url.Parse(link)
	if err != nil || u.Host != "panel.example" || u.Path != "/enter/"+aPublicID || u.RawQuery != "" {
		t.Fatalf("link: %q", link)
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(u.Fragment)
	if err != nil || len(raw) != 32 {
		t.Fatal("expected a 32-byte token in the fragment")
	}
	d := sha256.Sum256(raw)
	key := "link:enter:" + hex.EncodeToString(d[:])
	got, err := store.GetDel(ctx, key)
	if err != nil || got != "1001:"+aPublicID {
		t.Fatalf("stored: %q %v", got, err)
	}
	if strings.Contains(link, "inst:") {
		t.Fatal("internal id in the link")
	}
	// Not their bot: the daemon says not found, nothing is minted.
	h.press(bob, btn.Data)
	txt, _ := h.screen()
	if strings.Contains(txt, "/enter/") {
		t.Fatal("a stranger got an entry link")
	}
}
