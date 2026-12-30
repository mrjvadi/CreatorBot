package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTheHealthcheckReportsWhatReadyzSays(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			t.Error(r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	if err := healthcheck(addr); err != nil {
		t.Fatal(err)
	}
	status = http.StatusServiceUnavailable
	if healthcheck(addr) == nil {
		t.Fatal("a service without NATS passed")
	}
	srv.Close()
	if healthcheck(addr) == nil {
		t.Fatal("a dead service passed")
	}
}
