package hub

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"strings"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/panel/internal/session"
)

// renewalConsole is the fake console plus the renewal controls.
type renewalConsole struct {
	*fakeConsole
	ops []string
	err error
}

func (r *renewalConsole) op(name, user, id string) (creatorv1.Instance, error) {
	r.ops = append(r.ops, name+":"+user+":"+id)
	if r.err != nil {
		return creatorv1.Instance{}, r.err
	}
	return creatorv1.Instance{ID: id, User: user, Cancelled: name == "cancel", AdminURL: "http://10.0.0.1:8081", Health: "healthy"}, nil
}
func (r *renewalConsole) RenewalCancel(_ context.Context, user, id string) (creatorv1.Instance, error) {
	return r.op("cancel", user, id)
}
func (r *renewalConsole) RenewalResume(_ context.Context, user, id string) (creatorv1.Instance, error) {
	return r.op("resume", user, id)
}

func renewalHarness(t *testing.T, tonAddr string) (*harness, *renewalConsole) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	sessions, _ := session.New([]byte(strings.Repeat("s", 32)), true)
	rc := &renewalConsole{fakeConsole: &fakeConsole{}}
	hs := &harness{t: t, now: time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC), up: upstream(t)}
	h, err := New(Config{PublicURL: public, BotToken: botToken, BotUsername: "hubbot", Key: priv,
		Console: rc, Admins: []int64{900}, TonDepositAddress: tonAddr},
		sessions, &fakeDir{}, func() time.Time { return hs.now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	hs.h = h
	return hs, rc
}

func TestRenewalCancelAndResume(t *testing.T) {
	h, rc := renewalHarness(t, "")
	c := h.login(100)

	// Login and same-origin are required, like every state change.
	expect(t, h.do("POST", "/api/instances/inst-c/renewal/cancel", nil, origin, `{}`), http.StatusUnauthorized)
	expect(t, h.do("POST", "/api/instances/inst-c/renewal/cancel", c, nil, `{}`), http.StatusForbidden)

	w := h.do("POST", "/api/instances/inst-c/renewal/cancel", c, origin, `{}`)
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"cancelled":true`) || strings.Contains(w.Body.String(), "10.0.0.1") {
		t.Fatalf("cancel body (admin address must never leave): %s", w.Body.String())
	}
	expect(t, h.do("POST", "/api/instances/inst-c/renewal/resume", c, origin, `{}`), 200)
	if len(rc.ops) != 2 || rc.ops[0] != "cancel:user:100:inst-c" || rc.ops[1] != "resume:user:100:inst-c" {
		t.Fatalf("ops: %v", rc.ops)
	}
}

func TestRenewalRefusalsKeepTheirReason(t *testing.T) {
	h, rc := renewalHarness(t, "")
	c := h.login(100)
	for _, reason := range []string{"term_over", "not_renewable"} {
		rc.err = errorsv1.New(errorsv1.CodeFailedPrecondition, "renewal: "+reason).WithReason(reason)
		w := h.do("POST", "/api/instances/inst-c/renewal/resume", c, origin, `{}`)
		expect(t, w, http.StatusConflict)
		if !strings.Contains(w.Body.String(), `"reason":"`+reason+`"`) {
			t.Fatalf("%s: %s", reason, w.Body.String())
		}
	}
	rc.err = errorsv1.New(errorsv1.CodeNotFound, "instance: not found")
	expect(t, h.do("POST", "/api/instances/other/renewal/cancel", c, origin, `{}`), http.StatusNotFound)
}

func TestRenewalOffWhenTheConsoleHasNoRenewals(t *testing.T) {
	h, _, _ := consoleHarness(t) // plain fake: no Renewals
	c := h.login(100)
	expect(t, h.do("POST", "/api/instances/inst-c/renewal/cancel", c, origin, `{}`), http.StatusServiceUnavailable)
}

func TestConfigExposesTheTonAddressOnlyWhenSet(t *testing.T) {
	const addr = "UQDrjaLahLkMB-hMCmkzOyBuHbBZwQ9yJ-hrcrr2l2k8Alsz"
	h, _ := renewalHarness(t, addr)
	w := h.do("GET", "/api/config", nil, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"ton_deposit_address":"`+addr+`"`) {
		t.Fatal(w.Body.String())
	}
	h, _ = renewalHarness(t, "")
	w = h.do("GET", "/api/config", nil, nil, "")
	if strings.Contains(w.Body.String(), "ton_deposit_address") {
		t.Fatalf("an unset address must be absent: %s", w.Body.String())
	}
}

func TestConfigExposesBotUsernamesOnlyWhenSet(t *testing.T) {
	h, _ := renewalHarness(t, "")
	w := h.do("GET", "/api/config", nil, nil, "")
	for _, k := range []string{"wallet_bot_username", "creator_bot_username", "ads_bot_username"} {
		if strings.Contains(w.Body.String(), k) {
			t.Fatalf("%s must be absent when unset: %s", k, w.Body.String())
		}
	}
	h.h.cfg.WalletBotUsername, h.h.cfg.CreatorBotUsername, h.h.cfg.AdsBotUsername = "walletbot", "creatorbot", "adsbot"
	w = h.do("GET", "/api/config", nil, nil, "")
	for _, want := range []string{`"wallet_bot_username":"walletbot"`, `"creator_bot_username":"creatorbot"`, `"ads_bot_username":"adsbot"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("missing %s: %s", want, w.Body.String())
		}
	}
}

func (r *renewalConsole) InstanceVersions(_ context.Context, user, id string, _ bool) (creatorv1.InstanceVersions, error) {
	r.ops = append(r.ops, "list:"+user+":"+id)
	return creatorv1.InstanceVersions{Instance: id}, r.err
}

func (r *renewalConsole) SetInstanceVersion(_ context.Context, user, id, version, key string, _ bool) (creatorv1.InstanceVersions, error) {
	r.ops = append(r.ops, "set:"+user+":"+id+":"+version+":"+key)
	return creatorv1.InstanceVersions{Instance: id}, r.err
}

func TestCustomerVersionsUsesSessionOwner(t *testing.T) {
	h, rc := renewalHarness(t, "")
	const path = "/api/instances/inst-c/versions"
	const req = `{"version_id":"ver-2","key":"once","user":"user:900"}`
	c := h.login(100)
	expect(t, h.do("GET", path, nil, nil, ""), http.StatusUnauthorized)
	expect(t, h.do("GET", path, c, nil, ""), http.StatusOK)
	expect(t, h.do("POST", path, c, nil, req), http.StatusForbidden)
	expect(t, h.do("POST", path, c, origin, `{}`), http.StatusBadRequest)
	expect(t, h.do("POST", path, c, origin, req), http.StatusOK)
	if got := strings.Join(rc.ops, ","); got != "list:user:100:inst-c,set:user:100:inst-c:ver-2:once" {
		t.Fatalf("operations: %s", got)
	}
	rc.err = errorsv1.New(errorsv1.CodeNotFound, "instance not found").WithReason(creatorv1.ReasonNotOwner)
	expect(t, h.do("POST", path, c, origin, req), http.StatusNotFound)
}
