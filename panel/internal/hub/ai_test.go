package hub

import (
	"crypto/ed25519"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mrjvadi/panel/internal/console"
	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
)

var adminAIRoutes = []struct{ method, path, body string }{
	{"GET", "/api/admin/ai/models", ""},
	{"POST", "/api/admin/ai/models", `{"alias":"a","upstream":"u","model":"m","input_nano_usd_per_mtok":1,"output_nano_usd_per_mtok":1,"max_output_tokens":100}`},
	{"GET", "/api/admin/ai/settings", ""},
	{"POST", "/api/admin/ai/settings", `{"settings":{"markup_bp":13000,"rate_ttl_seconds":3600,"requests_per_minute":30},"new_rate":true}`},
	{"GET", "/api/admin/ai/usage", ""},
}

func TestAIAdminRoutesAreForTheOperatorFromThisSiteOnly(t *testing.T) {
	a := newAIHarness(t)
	customer, operator := a.login(100), a.login(900)
	for _, r := range adminAIRoutes {
		expect(t, a.do(r.method, r.path, nil, origin, r.body), http.StatusUnauthorized)
		expect(t, a.do(r.method, r.path, customer, origin, r.body), http.StatusForbidden)
		if r.method == "POST" {
			expect(t, a.do(r.method, r.path, operator, map[string]string{"Origin": "https://evil.example"}, r.body), http.StatusForbidden)
		}
	}
	if len(a.ai.actors) != 0 {
		t.Fatalf("aigate was asked: %v", a.ai.actors)
	}
}

func TestTheAIActorIsTheSessionAndListsAreNeverNull(t *testing.T) {
	a := newAIHarness(t)
	op := a.login(900)
	for _, r := range adminAIRoutes {
		w := a.do(r.method, r.path, op, origin, r.body)
		expect(t, w, http.StatusOK)
		if strings.Contains(w.Body.String(), ":null") {
			t.Fatalf("%s: %s", r.path, w.Body.String())
		}
	}
	if !slices.Equal(a.ai.actors, []int64{900, 900, 900}) || !slices.Equal(a.ai.newRate, []bool{true}) {
		t.Fatalf("actors %v new_rate %v", a.ai.actors, a.ai.newRate)
	}
	w := a.do("GET", "/api/admin/ai/settings", op, nil, "")
	if !strings.Contains(w.Body.String(), `"now_unix":`) {
		t.Fatal(w.Body.String())
	}
	w = a.do("GET", "/api/instances/inst-c/ai", a.login(100), nil, "")
	expect(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), `"models":[]`) {
		t.Fatal(w.Body.String())
	}
}

func TestOnlyTheOwnerOfACapableBotReachesItsSwitch(t *testing.T) {
	a := newAIHarness(t)
	on := `{"enabled":true,"daily_limit_nano":0}`
	expect(t, a.do("POST", "/api/instances/inst-c/ai", nil, origin, on), http.StatusUnauthorized)
	expect(t, a.do("POST", "/api/instances/inst-c/ai", a.login(200), origin, on), http.StatusNotFound)
	expect(t, a.do("GET", "/api/instances/inst-c/ai", a.login(200), nil, ""), http.StatusNotFound)
	expect(t, a.do("POST", "/api/instances/inst-c/ai", a.login(100), map[string]string{"Origin": "https://evil.example"}, on), http.StatusForbidden)
	expect(t, a.switchAI(`{"enabled":true,"daily_limit_nano":-1}`), http.StatusBadRequest)

	a.ai.product = "uploader"
	w := a.switchAI(on)
	expect(t, w, http.StatusNotFound)
	if !strings.Contains(w.Body.String(), "ai_not_supported") || len(a.ai.sets) != 0 || len(a.bot.got) != 0 {
		t.Fatalf("%s %v %v", w.Body.String(), a.ai.sets, a.bot.got)
	}
}

func TestNoReleasedProductCanBeSwitchedOnYet(t *testing.T) {
	a := newAIHarness(t)
	a.h.cfg.AIProducts = nil
	expect(t, a.switchAI(`{"enabled":true}`), http.StatusNotFound)
	w := a.do("GET", "/api/config", nil, nil, "")
	if !strings.Contains(w.Body.String(), `"ai_products":[]`) {
		t.Fatal(w.Body.String())
	}
}

func TestSwitchingOnHandsTheNewKeyToTheBotAndNowhereElse(t *testing.T) {
	a := newAIHarness(t)
	w := a.switchAI(`{"enabled":true,"daily_limit_nano":500000000}`)
	expect(t, w, http.StatusOK)
	a.noSecret(w)
	if len(a.ai.sets) != 1 || !a.ai.sets[0].NewKey || a.ai.sets[0].User != "user:100" || a.ai.sets[0].Instance != "inst-c" || a.ai.sets[0].DailyLimitNano != 500000000 {
		t.Fatalf("owner.set: %+v", a.ai.sets)
	}
	if len(a.bot.got) != 1 {
		t.Fatalf("bot got %d requests", len(a.bot.got))
	}
	got := a.bot.got[0]
	if got.method != "PUT" || got.path != "/api/ai-key" || got.key != "aik-secret-x" {
		t.Fatalf("bot got %+v", got)
	}
	pub := a.h.cfg.Key.Public().(ed25519.PublicKey)
	id, err := panelv1.Verify(pub, got.identity, "inst-c", a.now)
	if err != nil || id.TelegramID != 100 {
		t.Fatalf("identity: %+v %v", id, err)
	}
}

func TestANewDailyLimitKeepsTheKeyTheBotHas(t *testing.T) {
	a := newAIHarness(t)
	a.ai.enabled = true
	expect(t, a.switchAI(`{"enabled":true,"daily_limit_nano":7}`), http.StatusOK)
	expect(t, a.switchAI(`{"enabled":false,"daily_limit_nano":7}`), http.StatusOK)
	if len(a.bot.got) != 0 || a.ai.sets[0].NewKey || a.ai.sets[1].NewKey || a.ai.sets[1].Enabled {
		t.Fatalf("%+v %v", a.ai.sets, a.bot.got)
	}
}

func TestABotThatDoesNotTakeTheKeyIsSwitchedOff(t *testing.T) {
	for name, edit := range map[string]func(aiHarness){
		"refuses":     func(a aiHarness) { a.bot.status = http.StatusForbidden },
		"no route":    func(a aiHarness) { a.bot.status = http.StatusNotFound },
		"broken":      func(a aiHarness) { a.bot.status = http.StatusInternalServerError },
		"redirects":   func(a aiHarness) { a.bot.status = http.StatusFound },
		"accepts 202": func(a aiHarness) { a.bot.status = http.StatusAccepted },
		"unreachable": func(a aiHarness) { a.bot.srv.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			a := newAIHarness(t)
			edit(a)
			w := a.switchAI(`{"enabled":true,"daily_limit_nano":9}`)
			expect(t, w, http.StatusBadGateway)
			a.noSecret(w)
			last := a.ai.sets[len(a.ai.sets)-1]
			if a.ai.enabled || last.Enabled || last.NewKey || last.DailyLimitNano != 9 {
				t.Fatalf("still on: %+v", a.ai.sets)
			}
			if !strings.Contains(w.Body.String(), "bot_refused_key") || !strings.Contains(w.Body.String(), "خاموش ماند") {
				t.Fatal(w.Body.String())
			}
			if len(a.bot.got) > 1 {
				t.Fatalf("a redirect was followed: %+v", a.bot.got)
			}
		})
	}
}

func TestABotWithoutAnAddressIsNeverSwitchedOn(t *testing.T) {
	a := newAIHarness(t)
	a.ai.botURL = ""
	w := a.switchAI(`{"enabled":true}`)
	expect(t, w, http.StatusConflict)
	if len(a.ai.sets) != 0 || !strings.Contains(w.Body.String(), "bot_not_ready") {
		t.Fatalf("%s %+v", w.Body.String(), a.ai.sets)
	}
}

func TestAFailedSwitchBackOffIsSaidOutLoud(t *testing.T) {
	a := newAIHarness(t)
	a.bot.status = http.StatusNotFound
	a.ai.setErr = func(r aiv1.OwnerSetRequest) error {
		if !r.Enabled {
			return errorsv1.New(errorsv1.CodeUnavailable, "gone")
		}
		return nil
	}
	w := a.switchAI(`{"enabled":true}`)
	expect(t, w, http.StatusBadGateway)
	a.noSecret(w)
	if !strings.Contains(w.Body.String(), "bot_refused_key_still_on") {
		t.Fatal(w.Body.String())
	}
}

func TestASwitchOnWithNoReplyIsUndone(t *testing.T) {
	a := newAIHarness(t)
	a.ai.setErr = func(r aiv1.OwnerSetRequest) error {
		if r.Enabled {
			return errorsv1.New(errorsv1.CodeDeadlineExceeded, "no reply")
		}
		return nil
	}
	w := a.switchAI(`{"enabled":true}`)
	expect(t, w, http.StatusGatewayTimeout)
	if len(a.ai.sets) != 2 || a.ai.sets[1].Enabled || len(a.bot.got) != 0 {
		t.Fatalf("%+v", a.ai.sets)
	}
}

func TestTwoSwitchesAtOnceLeaveTheBotWithTheKeyAigateHas(t *testing.T) {
	a := newAIHarness(t)
	c := a.login(100)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.do("POST", "/api/instances/inst-c/ai", c, origin, `{"enabled":true}`)
		}()
	}
	wg.Wait()
	if a.ai.issued != 1 || len(a.bot.got) != 1 {
		t.Fatalf("issued %d keys, delivered %d", a.ai.issued, len(a.bot.got))
	}
}

func TestWithNoAigateEveryAIRouteSaysSoAndTheRestWorks(t *testing.T) {
	a := newAIHarness(t)
	for name, c := range map[string]console.Console{
		"nobody on the bus": busConsole{a.ai, emptyBus(t)},
		"no AI client":      struct{ console.Console }{a.ai},
	} {
		a.h.cfg.Console = c
		var got []*httptest.ResponseRecorder
		for _, r := range adminAIRoutes {
			got = append(got, a.do(r.method, r.path, a.login(900), origin, r.body))
		}
		got = append(got, a.do("GET", "/api/instances/inst-c/ai", a.login(100), nil, ""), a.switchAI(`{"enabled":true}`))
		for i, w := range got {
			if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "ai_not_running") || !strings.Contains(w.Body.String(), "هوش مصنوعی هنوز فعال نشده") {
				t.Fatalf("%s #%d: %d %s", name, i, w.Code, w.Body.String())
			}
		}
		expect(t, a.do("GET", "/api/instances", a.login(100), nil, ""), http.StatusOK)
		expect(t, a.do("GET", "/api/catalog", a.login(100), nil, ""), http.StatusOK)
	}
}

func TestAValueTheContractRefusesIsTheCallersError(t *testing.T) {
	a := newAIHarness(t)
	a.h.cfg.Console = busConsole{a.ai, emptyBus(t)}
	w := a.do("POST", "/api/admin/ai/settings", a.login(900), origin, `{"settings":{"markup_bp":1}}`)
	expect(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "bad_value") {
		t.Fatal(w.Body.String())
	}
}
