package hub

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMuseStatusIsBearerOnlyAndNeverSignsOrForwardsSessions(t *testing.T) {
	h := newHarness(t)
	var calls atomic.Int64
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.RequestURI() != "/muse/v1/status" || r.Header.Get("Authorization") != "Bearer muse-token" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
		for name := range r.Header {
			if name != "Authorization" && name != "User-Agent" && name != "Accept-Encoding" {
				t.Errorf("unexpected header: %s", name)
			}
		}
		body, _ := io.ReadAll(r.Body)
		if len(body) != 0 {
			t.Error("forwarded request body")
		}
		w.Header().Set("Set-Cookie", "secret=1")
		w.Header().Set("X-Panel-Identity", "secret")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer svc.Close()
	h.h.cfg.AgentURL, _ = url.Parse(svc.URL + "/api?internal=secret")
	w := h.do("GET", "/muse/v1/status?token=ignored", h.login(100), map[string]string{"Authorization": "Bearer muse-token", "X-Panel-Identity": "forged", "X-Extra": "secret"}, "ignored")
	expect(t, w, http.StatusOK)
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Set-Cookie") != "" || w.Header().Get("X-Panel-Identity") != "" {
		t.Fatal(w.Header())
	}
	for _, method := range []string{"HEAD", "POST", "PUT", "DELETE"} {
		expect(t, h.do(method, "/muse/v1/status", nil, map[string]string{"Authorization": "Bearer muse-token"}, ""), http.StatusMethodNotAllowed)
	}
	for _, auth := range []string{"", "Basic abc", "Bearer ", "Bearer first, Bearer second", "Bearer token token", "Bearer ="} {
		expect(t, h.do("GET", "/muse/v1/status", h.login(100), map[string]string{"Authorization": auth}, ""), http.StatusUnauthorized)
	}
	r := httptest.NewRequest("GET", "/muse/v1/status", nil)
	r.Header.Add("Authorization", "Bearer first")
	r.Header.Add("Authorization", "Bearer second")
	dup := httptest.NewRecorder()
	h.h.ServeHTTP(dup, r)
	expect(t, dup, http.StatusUnauthorized)
	if calls.Load() != 1 {
		t.Fatalf("denied requests reached service: %d", calls.Load())
	}
}

func TestMuseStatusRejectsRedirectsOversizeAndCanceledResponses(t *testing.T) {
	h := newHarness(t)
	var followed atomic.Bool
	svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/muse/v1/status" {
			followed.Store(true)
			return
		}
		switch r.Header.Get("Authorization") {
		case "Bearer redirect":
			http.Redirect(w, r, "/api/status", http.StatusFound)
		case "Bearer large":
			_, _ = io.WriteString(w, strings.Repeat("x", museStatusLimit+1))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
		}
	}))
	defer svc.Close()
	h.h.cfg.AgentURL, _ = url.Parse(svc.URL)
	for _, token := range []string{"redirect", "large"} {
		w := h.do("GET", "/muse/v1/status", nil, map[string]string{"Authorization": "Bearer " + token}, "")
		expect(t, w, http.StatusBadGateway)
		if w.Header().Get("Location") != "" {
			t.Error("redirect escaped")
		}
	}
	if followed.Load() {
		t.Fatal("upstream redirect followed")
	}
	expect(t, h.do("GET", "/muse/v1/status", nil, map[string]string{"Authorization": "Bearer invalid"}, ""), http.StatusUnauthorized)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest("GET", "/muse/v1/status", nil).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer token")
	w := httptest.NewRecorder()
	h.h.ServeHTTP(w, r)
	expect(t, w, http.StatusBadGateway)
}
