package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAProvidersKeyIsStoredSealedAndNeverReturned(t *testing.T) {
	w := newWorld(t)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(srv.Close)
	const secret = "sk-very-secret-key"
	body := fmt.Sprintf(`{"kind":"image","name":"draw","base_url":%q,"model":"m","key":%q}`, srv.URL, secret)
	status, got, raw := w.do("POST", "/api/providers", body)
	if status != http.StatusCreated || got["has_key"] != true || got["enabled"] != true || strings.Contains(raw, secret) {
		t.Fatalf("%d %s", status, raw)
	}
	_, _, raw = w.do("GET", "/api/providers", "")
	if strings.Contains(raw, secret) || !strings.Contains(raw, `"seal_ready":true`) {
		t.Fatalf("list: %s", raw)
	}
	rows, err := w.store.Providers(t.Context())
	if err != nil || len(rows) != 1 || strings.Contains(string(rows[0].Sealed), secret) {
		t.Fatalf("stored: %v %v", rows, err)
	}
	path := fmt.Sprintf("/api/providers/%d", rows[0].ID)
	if status, got, raw = w.do("POST", path+"/test", ""); status != http.StatusOK || got["ok"] != false || got["error"] != "auth" {
		t.Errorf("test: %d %s", status, raw)
	}
	// The kept key is not carried to another address.
	if status, _, raw = w.do("PUT", path, `{"base_url":"http://elsewhere.test/v1"}`); status != http.StatusUnprocessableEntity {
		t.Errorf("moved the key: %d %s", status, raw)
	}
	if status, got, raw = w.do("PUT", path, `{"key":"","enabled":false}`); status != http.StatusOK || got["has_key"] != false || got["enabled"] != false {
		t.Errorf("remove key: %d %s", status, raw)
	}
	if status, _, raw = w.do("POST", "/api/providers", `{"kind":"shell","name":"x","base_url":"http://a","model":"m"}`); status != http.StatusUnprocessableEntity {
		t.Errorf("kind: %d %s", status, raw)
	}
	if status, _, _ = w.do("DELETE", path, ""); status != http.StatusOK {
		t.Error("delete", status)
	}
}
