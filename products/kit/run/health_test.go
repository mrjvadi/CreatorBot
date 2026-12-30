package run

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
)

func get(h http.Handler, path string) (int, string) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec.Code, rec.Body.String()
}

func TestHealthReportsStartingOkDownAndStopping(t *testing.T) {
	h := &Health{}
	want := func(code int, body string) {
		t.Helper()
		if c, b := get(h, productv1.HealthPath); c != code || b != body {
			t.Fatalf("got %d %q, want %d %q", c, b, code, body)
		}
	}
	want(http.StatusServiceUnavailable, "{\"status\":\"starting\"}\n")
	healthy := true
	h.Ready(func(context.Context) error {
		if healthy {
			return nil
		}
		return errors.New("db away")
	})
	want(http.StatusOK, "{\"status\":\"ok\"}\n")
	healthy = false
	want(http.StatusServiceUnavailable, "{\"status\":\"down\"}\n")
	h.Stopping()
	want(http.StatusServiceUnavailable, "{\"status\":\"stopping\"}\n")
}

func TestHealthAnswersOnlyItsOwnPath(t *testing.T) {
	if c, _ := get(&Health{}, "/other"); c != http.StatusNotFound {
		t.Fatal(c)
	}
}
