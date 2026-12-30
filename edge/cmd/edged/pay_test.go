package main

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An edge keeps payment calls only for a main server that says it takes them.
func TestTheEdgeIsToldThatPaymentRoutesAreHere(t *testing.T) {
	h := controlHandler(func() string { return "bots.test" }, slog.New(slog.DiscardHandler), nil, http.NotFoundHandler())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/config", nil))
	if !strings.Contains(w.Body.String(), `"pay":"1"`) {
		t.Fatalf("%s", w.Body)
	}
}
