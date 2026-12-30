package search

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEverySearchNamesACallerAndTheAskersLanguage(t *testing.T) {
	var got *http.Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		_, _ = io.WriteString(w, `{"results":[]}`)
	}))
	defer srv.Close()
	if _, err := New(srv.URL).Search(WithLang(context.Background(), "fa"), "هوا", false, 3); err != nil {
		t.Fatal(err)
	}
	if got.Header.Get("X-Real-IP") != "127.0.0.1" || got.Header.Get("X-Forwarded-For") != "127.0.0.1" || got.URL.Query().Get("language") != "fa-IR" {
		t.Error(got.Header, got.URL.RawQuery)
	}
}
