package hub

import (
	"context"
	"crypto/rand"
	"github.com/mrjvadi/platform-sdk-go/redisx"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/mrjvadi/panel/internal/baseprog"
)

func TestBaseProgCatalogRequiresPlatformAdmin(t *testing.T) {
	h, _, _ := consoleHarness(t)
	h.h.cfg.BaseProgDiscovery = func(context.Context) ([]baseprog.Service, error) {
		return []baseprog.Service{{Name: "future-data-feed", Version: "1.0.0", Instances: 1}}, nil
	}
	const path = "/api/admin/baseprog/services"
	expect(t, h.do("GET", path, h.login(100), nil, ""), http.StatusForbidden)
	res := h.do("GET", path, h.login(900), nil, "")
	expect(t, res, http.StatusOK)
	if !strings.Contains(res.Body.String(), "future-data-feed") {
		t.Fatal(res.Body.String())
	}
}

func TestBaseProgOfferRequiresAdminAndPersists(t *testing.T) {
	redisURL := os.Getenv("PANEL_AUTH_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("set PANEL_AUTH_TEST_REDIS_URL for the price persistence test")
	}
	store, err := redisx.Open(context.Background(), redisURL, "panel-offer-test:"+rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = store.Del(context.Background(), baseprog.OfferKey("currency"))
		_ = store.Close()
	})
	h, _, _ := consoleHarness(t)
	h.h.cfg.PanelAuth = store
	h.h.cfg.BaseProgDiscovery = func(context.Context) ([]baseprog.Service, error) {
		return []baseprog.Service{{Name: "currency", Endpoints: []string{"svc.v1.currency.symbol"}}}, nil
	}
	const path = "/api/admin/baseprog/services"
	const body = `{"price_minor_per_1000":100000000,"requests_per_minute":30,"base_url":"https://api.example.com/"}`
	header := map[string]string{"Origin": h.h.cfg.PublicURL}
	expect(t, h.do("PUT", path+"/currency/offer", h.login(100), header, body), http.StatusForbidden)
	expect(t, h.do("PUT", path+"/currency/offer", h.login(900), nil, body), http.StatusForbidden)
	expect(t, h.do("PUT", path+"/currency/offer", h.login(900), header, body), http.StatusOK)
	res := h.do("GET", path, h.login(900), nil, "")
	expect(t, res, http.StatusOK)
	if !strings.Contains(res.Body.String(), `"price_minor_per_1000":100000000`) ||
		!strings.Contains(res.Body.String(), `"base_url":"https://api.example.com"`) {
		t.Fatal(res.Body.String())
	}
}
