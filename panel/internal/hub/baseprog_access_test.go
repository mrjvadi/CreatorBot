package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/panel/internal/baseprog"
)

const accessPath = "/api/admin/baseprog/services"

func (s *svcHarness) switchTo(t *testing.T, service string, private, public bool, want int) string {
	t.Helper()
	body, _ := json.Marshal(map[string]bool{"private": private, "public": public})
	w := s.do("PUT", accessPath+"/"+service+"/access", s.login(900), origin, string(body))
	expect(t, w, want)
	return w.Body.String()
}

func (s *svcHarness) views(t *testing.T) map[string]serviceAccessView {
	t.Helper()
	w := s.do("GET", accessPath, s.login(900), nil, "")
	expect(t, w, 200)
	var out struct{ Services []serviceAccessView }
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	byName := map[string]serviceAccessView{}
	for _, v := range out.Services {
		byName[v.Name] = v
	}
	return byName
}

func TestTheAccessPageListsEveryServiceWithItsDefaults(t *testing.T) {
	s := newSvcHarness(t)
	v := s.views(t)
	if len(v) != 11 {
		t.Fatalf("%d services", len(v))
	}
	cur, news, feed := v["currency"], v["news"], v["futurefeed"]
	if !cur.Private || !cur.Public || cur.Instances != 2 || cur.Blocked != "" || cur.PublicBlocked != "" || !cur.Checkable {
		t.Fatalf("%+v", cur)
	}
	// Not reporting: still shown, and still on as before.
	if !news.Public || news.Instances != 0 || news.Blocked == "" {
		t.Fatalf("%+v", news)
	}
	if !feed.Private || feed.Public || feed.Documented || feed.Blocked != "" || feed.PublicBlocked == "" || feed.Checkable {
		t.Fatalf("%+v", feed)
	}
	if v["chart"].Checkable {
		t.Fatal("chart uploads a picture; it is never probed")
	}
}

func TestAHiddenServiceIsNotInTheGuide(t *testing.T) {
	s := newSvcHarness(t)
	customer, admin := s.login(100), s.login(900)
	s.switchTo(t, "currency", true, false, 200)
	for _, path := range []string{"/api/services/currency", "/api/services/currency/keys"} {
		expect(t, s.do("GET", path, customer, nil, ""), http.StatusNotFound)
		w := s.do("GET", path, admin, nil, "")
		expect(t, w, 200)
		if !strings.Contains(w.Body.String(), "۱۷۷٬۲۵۰") {
			t.Fatalf("the admin's preview: %s", w.Body.String())
		}
	}
	if body := s.do("GET", "/api/services", customer, nil, "").Body.String(); strings.Contains(body, `"currency"`) {
		t.Fatal(body)
	}
	if body := s.do("GET", "/api/services", admin, nil, "").Body.String(); !strings.Contains(body, `"private_only":true`) {
		t.Fatal(body)
	}
	s.switchTo(t, "currency", false, false, 200)
	expect(t, s.do("GET", "/api/services/currency", admin, nil, ""), http.StatusNotFound)
}

func TestASwitchedOffServiceIsAnUnknownEndpointToTokens(t *testing.T) {
	s := newSvcHarness(t)
	_, customer := s.createToken(t, 100, "c")
	_, owner := s.createToken(t, 900, "o")
	const path = "/api/v1/currency/symbol?symbol=usd"
	expect(t, s.api("GET", path, customer, nil), 200)

	s.switchTo(t, "currency", true, false, 200)
	unknown := s.api("GET", "/api/v1/currency/nothing", customer, nil)
	calls, counted := s.bus.count(), s.do("GET", "/api/tokens", s.login(100), nil, "").Body.String()
	w := s.api("GET", path, customer, nil)
	expect(t, w, http.StatusNotFound)
	if w.Body.String() != unknown.Body.String() || w.Header().Get("X-RateLimit-Limit") != "" {
		t.Fatalf("%s", w.Body.String())
	}
	if s.bus.count() != calls || s.do("GET", "/api/tokens", s.login(100), nil, "").Body.String() != counted {
		t.Fatal("a refused call reached the upstream or was counted")
	}
	expect(t, s.api("GET", path, owner, nil), 200)
	expect(t, s.api("GET", path, "", nil), http.StatusUnauthorized)
	s.switchTo(t, "currency", false, false, 200)
	expect(t, s.api("GET", path, owner, nil), http.StatusNotFound)
}

func TestOnlyWhatGoesOnIsJudged(t *testing.T) {
	s := newSvcHarness(t)
	// Undocumented: private yes, public never.
	if body := s.switchTo(t, "futurefeed", true, true, http.StatusConflict); !strings.Contains(body, "مستندی ندارد") {
		t.Fatal(body)
	}
	s.switchTo(t, "futurefeed", false, false, 200)
	s.switchTo(t, "futurefeed", true, false, 200)

	// Not reporting: on stays on, off is always allowed, on again is refused.
	s.switchTo(t, "news", true, true, 200)
	s.switchTo(t, "news", false, true, 200)
	s.switchTo(t, "news", false, false, 200)
	for _, want := range [][2]bool{{true, false}, {false, true}} {
		if body := s.switchTo(t, "news", want[0], want[1], http.StatusConflict); !strings.Contains(body, "گزارش نمی‌دهد") {
			t.Fatal(body)
		}
	}

	// A failed check.
	if err := baseprog.SaveCheck(context.Background(), s.store, "currency", baseprog.Check{At: time.Now(), Reason: "فهرست خالی"}); err != nil {
		t.Fatal(err)
	}
	s.switchTo(t, "currency", false, false, 200)
	if body := s.switchTo(t, "currency", false, true, http.StatusConflict); !strings.Contains(body, "فهرست خالی") {
		t.Fatal(body)
	}

	// The service list cannot be read.
	s.h.cfg.BaseProgDiscovery = func(context.Context) ([]baseprog.Service, error) { return nil, errors.New("away") }
	s.h.discOK = false
	if body := s.switchTo(t, "weather", true, true, 200); body == "" {
		t.Fatal("what is on may stay")
	}
	s.switchTo(t, "weather", false, false, 200)
	if body := s.switchTo(t, "weather", true, false, http.StatusConflict); !strings.Contains(body, "در دسترس نیست") {
		t.Fatal(body)
	}

	admin := s.login(900)
	expect(t, s.do("PUT", accessPath+"/weather/access", admin, origin, `{"public":false}`), http.StatusBadRequest)
	s.h.discOK = false
	s.h.cfg.BaseProgDiscovery = func(context.Context) ([]baseprog.Service, error) { return nil, nil }
	expect(t, s.do("PUT", accessPath+"/nosuch/access", admin, origin, `{"private":false,"public":false}`), http.StatusNotFound)
}

func TestTheCheckButtonStoresWhatItFound(t *testing.T) {
	s := newSvcHarness(t)
	admin := s.login(900)
	s.bus.mu.Lock()
	s.bus.reply = func(string, []byte) (*nats.Msg, error) { return busMsg(`{"price":0,"symbols":[]}`), nil }
	s.bus.mu.Unlock()
	w := s.do("POST", accessPath+"/currency/check", admin, origin, "")
	expect(t, w, 200)
	if c := s.views(t)["currency"].Check; c == nil || !c.OK {
		t.Fatalf("a price of zero is still an answer: %+v", c)
	}
	s.bus.mu.Lock()
	s.bus.reply = func(string, []byte) (*nats.Msg, error) { return busMsg(`{}`), nil }
	s.bus.mu.Unlock()
	expect(t, s.do("POST", accessPath+"/currency/check", admin, origin, ""), 200)
	if v := s.views(t)["currency"]; v.Check == nil || v.Check.OK || !v.Public || v.Blocked == "" {
		t.Fatalf("stays on, with the warning: %+v", v)
	}
	expect(t, s.do("POST", accessPath+"/chart/check", admin, origin, ""), http.StatusBadRequest)
	expect(t, s.do("POST", accessPath+"/futurefeed/check", admin, origin, ""), http.StatusBadRequest)
	expect(t, s.do("POST", accessPath+"/news/check", admin, origin, ""), http.StatusConflict)
}

func TestAnOperatorWhoIsNotAnAdminMayOnlyLook(t *testing.T) {
	s := newSvcHarness(t)
	console := &accessConsole{fakeConsole: &fakeConsole{}, perms: map[string][]string{"user:555": {creatorv1.PermMonitoring}}}
	s.h.cfg.Console = console
	staff := s.login(testStaff)
	expect(t, s.do("GET", accessPath, staff, nil, ""), 200)
	expect(t, s.do("PUT", accessPath+"/currency/access", staff, origin, `{"private":false,"public":false}`), http.StatusForbidden)
	expect(t, s.do("POST", accessPath+"/currency/check", staff, origin, ""), http.StatusForbidden)
	if !s.views(t)["currency"].Public {
		t.Fatal("changed by an operator")
	}
	s.switchTo(t, "currency", true, false, 200)
	// The operator is not an admin: a private service is hidden from them.
	expect(t, s.do("GET", "/api/services/currency", staff, nil, ""), http.StatusNotFound)
	last := console.log[len(console.log)-1]
	if last.Action != "PUT "+accessPath+"/{service}/access" || !strings.Contains(string(last.After), `"public":false`) {
		t.Fatalf("audit: %+v %s", last, last.After)
	}
}
