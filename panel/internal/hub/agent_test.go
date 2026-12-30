package hub

import (
	"crypto/ed25519"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
)

func TestTheAgentPagesAreForPlatformAdminsAndReachOnlyTheListedRoutes(t *testing.T) {
	h, _, _ := consoleHarness(t)
	pub := h.h.cfg.Key.Public().(ed25519.PublicKey)

	var seen []string
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := panelv1.Verify(pub, r.Header.Get(panelv1.HeaderIdentity), "platform-nilagent", h.now)
		if err != nil || id.TelegramID != 900 || r.Header.Get("Cookie") != "" || r.Header.Get("X-Panel-Fake") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		w.Header().Set("Set-Cookie", "stolen=1")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer svc.Close()

	admin, customer := h.login(900), h.login(100)
	const status = "/api/admin/agent/status"
	expect(t, h.do("GET", status, admin, nil, ""), http.StatusServiceUnavailable)
	h.h.cfg.AgentURL, _ = url.Parse(svc.URL)

	expect(t, h.do("GET", status, nil, nil, ""), http.StatusUnauthorized)
	expect(t, h.do("GET", status, customer, nil, ""), http.StatusForbidden)
	expect(t, h.do("PUT", "/api/admin/agent/settings", admin, map[string]string{"Origin": "https://evil.example"}, "{}"), http.StatusForbidden)
	for _, c := range [][2]string{
		{"GET", "/api/admin/agent/metrics"}, {"DELETE", "/api/admin/agent/settings"},
		{"GET", "/api/admin/agent/people/5"}, {"PUT", "/api/admin/agent/people/abc"},
		{"POST", "/api/admin/agent/knowledge"}, {"GET", "/api/admin/agent/providers/3"},
		{"POST", "/api/admin/agent/learned"}, {"DELETE", "/api/admin/agent/people/5/requests/abc"},
		{"POST", "/api/admin/agent/groups/-100/requests"},
		{"PUT", "/api/admin/agent/people/..%2Fsettings"},
	} {
		expect(t, h.do(c[0], c[1], admin, origin, "{}"), http.StatusNotFound)
	}
	if len(seen) != 0 {
		t.Fatalf("a refused request reached the service: %v", seen)
	}

	w := h.do("GET", "/api/admin/agent/runs?limit=20&outcome=failed", admin, map[string]string{"X-Panel-Fake": "1"}, "")
	expect(t, w, http.StatusOK)
	if w.Header().Get("Set-Cookie") != "" {
		t.Fatal("the service set a cookie on the panel")
	}
	expect(t, h.do("PUT", "/api/admin/agent/people/3000000001", admin, origin, `{"allowed":true}`), http.StatusOK)
	expect(t, h.do("DELETE", "/api/admin/agent/people/3000000001/data", admin, origin, ""), http.StatusOK)
	expect(t, h.do("POST", "/api/admin/agent/try", admin, origin, `{"message":"hi"}`), http.StatusOK)
	// a group's id is negative
	expect(t, h.do("PUT", "/api/admin/agent/groups/-1001234567890", admin, origin, `{"state":"approved"}`), http.StatusOK)
	expect(t, h.do("GET", "/api/admin/agent/knowledge?q=x&age=stale", admin, nil, ""), http.StatusOK)
	expect(t, h.do("POST", "/api/admin/agent/knowledge/7/refresh", admin, origin, ""), http.StatusOK)
	expect(t, h.do("DELETE", "/api/admin/agent/groups/-1001234567890/requests/4", admin, origin, ""), http.StatusOK)
	expect(t, h.do("DELETE", "/api/admin/agent/learned", admin, origin, ""), http.StatusOK)
	expect(t, h.do("POST", "/api/admin/agent/providers", admin, origin, `{"kind":"chat"}`), http.StatusOK)
	expect(t, h.do("POST", "/api/admin/agent/providers/3/test", admin, origin, ""), http.StatusOK)
	// the agent's own page, the editor of its menu buttons
	expect(t, h.do("GET", "/platform-bots/nil/", customer, nil, ""), http.StatusForbidden)
	before := len(seen)
	expect(t, h.do("GET", "/platform-bots/nil/api/texts", admin, nil, ""), http.StatusOK)
	expect(t, h.do("PUT", "/platform-bots/nil/api/texts", admin, map[string]string{"Origin": "https://evil.example"}, `{}`), http.StatusForbidden)
	if len(seen) != before+1 || seen[before] != "GET /api/texts " {
		t.Fatal(seen[before:])
	}
	seen = seen[:before]
	// a write from the customer or from another site never arrives
	expect(t, h.do("DELETE", "/api/admin/agent/learned", customer, origin, ""), http.StatusForbidden)
	expect(t, h.do("PUT", "/api/admin/agent/providers/3", admin, map[string]string{"Origin": "https://evil.example"}, `{}`), http.StatusForbidden)
	want := []string{
		"GET /api/runs?limit=20&outcome=failed ", `PUT /api/people/3000000001 {"allowed":true}`,
		"DELETE /api/people/3000000001/data ", `POST /api/try {"message":"hi"}`,
		`PUT /api/groups/-1001234567890 {"state":"approved"}`, "GET /api/knowledge?q=x&age=stale ", "POST /api/knowledge/7/refresh ",
		"DELETE /api/groups/-1001234567890/requests/4 ", "DELETE /api/learned ", `POST /api/providers {"kind":"chat"}`,
		"POST /api/providers/3/test ",
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("service saw %q", seen)
	}

	svc.Close()
	expect(t, h.do("GET", status, admin, nil, ""), http.StatusBadGateway)
}

func TestATryMayTakeTheAgentsWholeThreeMinutes(t *testing.T) {
	for _, r := range agentRoutes() {
		if r.path == "/try" && r.limit <= 3*time.Minute {
			t.Fatalf("/try is cut off after %s", r.limit)
		}
	}
}
