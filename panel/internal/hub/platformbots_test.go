package hub

import (
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
)

func TestPlatformBotsAreForPlatformAdminsAndCarryTheirOwnIdentity(t *testing.T) {
	h, old, _ := consoleHarness(t)
	h.h.cfg.Console = &fakeUserAdmin{fakeConsole: old}
	pub := h.h.cfg.Key.Public().(ed25519.PublicKey)

	var paths, bodies []string
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := panelv1.Verify(pub, r.Header.Get(panelv1.HeaderIdentity), "platform-wallet", h.now)
		if err != nil || id.TelegramID != 900 || r.Header.Get("Cookie") != "" || r.Header.Get("X-Panel-Fake") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		paths = append(paths, r.URL.Path)
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		_ = json.NewEncoder(w).Encode(map[string]int{"added": 1})
	}))
	defer svc.Close()

	admin, customer := h.login(900), h.login(100)
	const page = "/platform-bots/wallet/api/me"
	// not configured
	expect(t, h.do("GET", page, admin, nil, ""), http.StatusServiceUnavailable)
	h.h.cfg.PlatformBotsURL, _ = url.Parse(svc.URL)

	expect(t, h.do("GET", page, nil, nil, ""), http.StatusUnauthorized)
	expect(t, h.do("GET", page, customer, nil, ""), http.StatusForbidden)
	expect(t, h.do("GET", "/api/admin/platform-bots", customer, nil, ""), http.StatusForbidden)
	expect(t, h.do("GET", "/platform-bots/uploader/api/me", admin, nil, ""), http.StatusNotFound)
	expect(t, h.do("PUT", "/platform-bots/wallet/api/features/topup", admin, map[string]string{"Origin": "https://evil.example"}, "{}"), http.StatusForbidden)
	if len(paths) != 0 {
		t.Fatalf("a refused request reached the service: %v", paths)
	}

	expect(t, h.do("GET", page, admin, map[string]string{"X-Panel-Fake": "1"}, ""), http.StatusOK)
	w := h.do("POST", "/api/admin/platform-bots/wallet/history", admin, origin, "")
	expect(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), `"added":1`) || !strings.Contains(w.Body.String(), `"found":1`) {
		t.Fatal(w.Body.String())
	}
	if len(paths) != 2 || paths[0] != "/b/wallet/api/me" || paths[1] != "/b/wallet/api/history" || bodies[1] != `{"users":[{"id":100,"first":"0001-01-01T00:00:00Z","last":"0001-01-01T00:00:00Z"}]}` {
		t.Fatalf("%v %v", paths, bodies)
	}
}
