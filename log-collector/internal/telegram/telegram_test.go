package telegram

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const fakeToken = "123456789:AAEabcdefghijklmnopqrstuvwxyz0123"

// Negative: plain http to a non-loopback host disables the notifier so the
// token in the URL path never crosses a network in clear.
func TestPlainHTTPNonLoopbackDisabled(t *testing.T) {
	if New("http://example.com", fakeToken, 1).Enabled() {
		t.Fatal("http non-loopback must be disabled")
	}
	if !New("http://127.0.0.1:8081", fakeToken, 1).Enabled() {
		t.Fatal("loopback local Bot API must stay enabled")
	}
	if !New("", fakeToken, 1).Enabled() {
		t.Fatal("default https must stay enabled")
	}
}

// A transport failure must not leak the token (Go errors embed the URL).
func TestErrorNeverContainsToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"ok":false,"description":"slow down","parameters":{"retry_after":7}}`))
	}))
	defer srv.Close()
	n := New(srv.URL, fakeToken, 1)
	err := n.SendToTopic(context.Background(), 0, "hi")
	if err == nil || !strings.Contains(err.Error(), "retry_after=7s") {
		t.Fatalf("429 not surfaced: %v", err)
	}
	if strings.Contains(err.Error(), fakeToken) {
		t.Fatalf("token leaked: %v", err)
	}
	dead := New("http://127.0.0.1:1", fakeToken, 1)
	err = dead.SendToTopic(context.Background(), 0, "hi")
	if err == nil || strings.Contains(err.Error(), fakeToken) {
		t.Fatalf("transport error leaks or missing: %v", err)
	}
}
