package hub

import (
	"crypto/ed25519"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"

	"github.com/mrjvadi/panel/internal/auth"
)

const secretToken = "8000000002:new-new-new-new-new-new-new-new"

func TestBotTokensAreForOwnersAndNeverAudited(t *testing.T) {
	h, console := accessHub(t)
	pub := h.h.cfg.Key.Public().(ed25519.PublicKey)
	console.perms[fmt.Sprint(testStaff)] = []string{"users.read"}
	var paths []string
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := panelv1.Verify(pub, r.Header.Get(panelv1.HeaderIdentity), "platform-tokens", h.now)
		if err != nil || id.TelegramID != testOwner {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		paths = append(paths, r.Method+" "+r.URL.Path+" "+strconv.FormatBool(strings.Contains(string(body), secretToken)))
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(svc.Close)
	h.h.cfg.PlatformBotsURL, _ = url.Parse(svc.URL)

	owner, body := h.login(testOwner), `{"token":"`+secretToken+`"}`
	for _, user := range []int64{testStaff, testStranger} {
		expect(t, h.do("GET", botTokensRoute, h.login(user), nil, ""), http.StatusForbidden)
		expect(t, h.do("POST", botTokensRoute+"/wallet", h.login(user), origin, body), http.StatusForbidden)
	}
	expect(t, h.do("GET", botTokensRoute, nil, nil, ""), http.StatusUnauthorized)
	expect(t, h.do("POST", botTokensRoute+"/wallet", owner, map[string]string{"Origin": "https://evil.example"}, body), http.StatusForbidden)
	expect(t, h.do("POST", botTokensRoute+"/uploader", owner, origin, body), http.StatusNotFound)
	if len(paths) != 0 {
		t.Fatalf("a refused request reached the service: %v", paths)
	}

	expect(t, h.do("GET", botTokensRoute, owner, nil, ""), http.StatusOK)
	for _, suffix := range []string{"/wallet/check", "/wallet", "/wallet/back"} {
		expect(t, h.do("POST", botTokensRoute+suffix, owner, origin, body), http.StatusOK)
	}
	want := "GET /tokens/api/bots false,POST /tokens/api/bots/wallet/check true,POST /tokens/api/bots/wallet true,POST /tokens/api/bots/wallet/back true"
	if strings.Join(paths, ",") != want {
		t.Fatal(paths)
	}
	audit := fmt.Sprintf("%+v", console.log)
	if !strings.Contains(audit, "/api/admin/bot-tokens/{bot}") || strings.Contains(audit, secretToken) {
		t.Fatalf("audit %s", audit)
	}
}

func TestLoginFollowsTheCreatorBot(t *testing.T) {
	h := newHarness(t)
	token, username := botToken, "hubbot"
	h.h.cfg.Bot = func() (string, string) { return token, username }
	enter := func(with string) int {
		q := auth.Sign(with, map[string]string{"id": "100", "auth_date": strconv.FormatInt(h.now.Unix(), 10)})
		return h.do("GET", "/auth/telegram?"+q.Encode(), nil, nil, "").Code
	}
	session := h.login(100)

	token, username = secretToken, "fresh_bot"
	if got := enter(secretToken); got != http.StatusSeeOther {
		t.Fatalf("the new bot: %d", got)
	}
	if got := enter(botToken); got != http.StatusForbidden {
		t.Fatalf("the replaced token still signs people in: %d", got)
	}
	expect(t, h.do("GET", "/api/me", session, nil, ""), http.StatusOK) // signed in already: stays
	w := h.do("GET", "/api/config", nil, nil, "")
	if !strings.Contains(w.Body.String(), `"bot_username":"fresh_bot"`) || strings.Contains(w.Body.String(), "new-new") {
		t.Fatal(w.Body.String())
	}
}

func TestLinksFollowTheLiveUsernames(t *testing.T) {
	h := newHarness(t)
	h.h.cfg.WalletBotUsername, h.h.cfg.AdsBotUsername = "env_wallet", "env_ads"
	h.h.cfg.Live = func(bot string) string {
		return map[string]string{"wallet": "new_wallet", "creator": "new_creator"}[bot]
	}
	body := h.do("GET", "/api/config", nil, nil, "").Body.String()
	// Switched, unknown (the environment's stays), and not configured (no link).
	if !strings.Contains(body, `"wallet_bot_username":"new_wallet"`) || !strings.Contains(body, `"ads_bot_username":"env_ads"`) ||
		strings.Contains(body, "new_creator") {
		t.Fatal(body)
	}
}
