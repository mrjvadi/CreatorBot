package link

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

type panel struct {
	mux   *http.ServeMux
	allow atomic.Bool
	store *PGStore
	self  Self
}

func newPanel(t *testing.T) *panel {
	t.Helper()
	db := newDB(t)
	p := &panel{mux: http.NewServeMux(), store: NewPGStore(tenantPool(t, db, "inst-a"), testBox(t, "a"))}
	p.self = Self{Address: AddressOf("inst-a"), Product: "member", Username: func() string { return "member_bot" }}
	p.allow.Store(true)
	Routes(p.mux, p.store, p.self, func(*http.Request) bool { return p.allow.Load() })
	return p
}

func (p *panel) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	p.mux.ServeHTTP(rec, req)
	return rec
}

func peerBody(address string) string {
	return `{"address":"` + address + `","product":"uploader","username":"up_bot","label":"my uploader"}`
}

func TestWithoutThePermissionEveryRouteIsRefused(t *testing.T) {
	p := newPanel(t)
	p.allow.Store(false)
	a := AddressOf("peer")
	for _, c := range [][2]string{
		{"GET", "/api/links/self"}, {"GET", "/api/links"}, {"POST", "/api/links"}, {"PUT", "/api/links/" + a},
		{"POST", "/api/links/" + a + "/connected"}, {"POST", "/api/links/" + a + "/rotate"}, {"DELETE", "/api/links/" + a},
	} {
		if rec := p.do(c[0], c[1], peerBody(a)); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d", c[0], c[1], rec.Code)
		}
	}
	if ps, _ := p.store.List(t.Context()); len(ps) != 0 {
		t.Fatal("a refused request changed something")
	}
}

func TestSelfTellsTheBrowserWhoThisBotIs(t *testing.T) {
	p := newPanel(t)
	rec := p.do("GET", "/api/links/self", "")
	var got map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 200 || got["address"] != p.self.Address || got["product"] != "member" || got["username"] != "member_bot" {
		t.Fatalf("%d %v", rec.Code, got)
	}
}

func TestTheProviderShowsANewKeyOnceAndNoListEverShowsItAgain(t *testing.T) {
	p := newPanel(t)
	peer := AddressOf("peer")
	rec := p.do("POST", "/api/links", peerBody(peer))
	if rec.Code != http.StatusCreated || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	var out struct {
		Link  pairView `json:"link"`
		KeyID uint16   `json:"key_id"`
		Key   string   `json:"key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if _, err := linkv1.ParseKey(out.Key); err != nil || out.KeyID != 1 || out.Link.Connected || out.Link.Role != Provider {
		t.Fatalf("%+v %v", out, err)
	}
	for _, path := range []string{"/api/links", "/api/links/self"} {
		got := p.do("GET", path, "")
		if strings.Contains(got.Body.String(), out.Key) || got.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s leaked the key or can be cached", path)
		}
	}
	conn := p.do("POST", "/api/links/"+peer+"/connected", "")
	if conn.Code != 200 || !strings.Contains(conn.Body.String(), `"connected":true`) || strings.Contains(conn.Body.String(), out.Key) {
		t.Fatalf("%d %s", conn.Code, conn.Body.String())
	}
}

func TestRotatingGivesANewKeyAndTheLinkIsPendingUntilConfirmed(t *testing.T) {
	p := newPanel(t)
	peer := AddressOf("peer")
	p.do("POST", "/api/links", peerBody(peer))
	p.do("POST", "/api/links/"+peer+"/connected", "")
	rec := p.do("POST", "/api/links/"+peer+"/rotate", "")
	var out issuedView
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 200 || out.KeyID != 2 || !out.Link.Rotating || out.Link.Connected || out.Key == "" {
		t.Fatalf("%d %+v", rec.Code, out)
	}
	if got := p.do("POST", "/api/links/"+peer+"/connected", ""); !strings.Contains(got.Body.String(), `"key_id":2`) {
		t.Fatalf("%s", got.Body.String())
	}
}

func TestTheConsumerStoresAKeyItWasGiven(t *testing.T) {
	p := newPanel(t)
	prov := AddressOf("prov")
	k, _ := linkv1.NewKey()
	body := `{"product":"member","username":"member_bot","label":"m","key_id":3,"key":"` + linkv1.EncodeKey(k) + `"}`
	rec := p.do("PUT", "/api/links/"+prov, body)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), linkv1.EncodeKey(k)) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	_, got, err := p.store.Signing(t.Context(), prov)
	if err != nil || got != k {
		t.Fatalf("the key was not stored: %v", err)
	}
}

func TestBadInputIsRefusedWithAShortCodeAndChangesNothing(t *testing.T) {
	p := newPanel(t)
	peer := AddressOf("peer")
	k, _ := linkv1.NewKey()
	good := linkv1.EncodeKey(k)
	cases := []struct {
		name, method, path, body string
		want                     int
	}{
		{"an address that is not one", "POST", "/api/links", peerBody("nope"), 400},
		{"pairing with itself", "POST", "/api/links", peerBody(p.self.Address), 400},
		{"an unknown field", "POST", "/api/links", `{"address":"` + peer + `","product":"u","evil":1}`, 400},
		{"no product", "POST", "/api/links", `{"address":"` + peer + `"}`, 400},
		{"a product that breaks the schema", "POST", "/api/links", `{"address":"` + peer + `","product":"UP PER"}`, 400},
		{"a key that is not a key", "PUT", "/api/links/" + peer, `{"product":"m","key_id":1,"key":"abc"}`, 400},
		{"a key id out of range", "PUT", "/api/links/" + peer, `{"product":"m","key_id":70000,"key":"` + good + `"}`, 400},
		{"an address in the path that is not one", "PUT", "/api/links/short", `{"product":"m","key_id":1,"key":"` + good + `"}`, 400},
		{"confirming nothing", "POST", "/api/links/" + peer + "/connected", "", 404},
		{"rotating nothing", "POST", "/api/links/" + peer + "/rotate", "", 404},
		{"deleting nothing", "DELETE", "/api/links/" + peer, "", 404},
	}
	for _, c := range cases {
		if rec := p.do(c.method, c.path, c.body); rec.Code != c.want {
			t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body.String())
		}
	}
	if ps, _ := p.store.List(t.Context()); len(ps) != 0 {
		t.Fatalf("something was stored: %v", ps)
	}
}

func TestPairingTheSameBotTwiceIsAConflictAndDeleteRemovesIt(t *testing.T) {
	p := newPanel(t)
	peer := AddressOf("peer")
	p.do("POST", "/api/links", peerBody(peer))
	if rec := p.do("POST", "/api/links", peerBody(peer)); rec.Code != http.StatusConflict {
		t.Fatalf("%d", rec.Code)
	}
	if rec := p.do("DELETE", "/api/links/"+peer, ""); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	if ps, _ := p.store.List(t.Context()); len(ps) != 0 {
		t.Fatal("still there")
	}
}
