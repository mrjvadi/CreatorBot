package hub

import (
	"context"
	"crypto/ed25519"
	"net/http"
	"strings"
	"testing"

	"github.com/mrjvadi/panel/internal/console"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
)

type fakeUserAdmin struct {
	*fakeConsole
	url    string
	grant  creatorv1.AdminUserPanelRequest
	credit creatorv1.AdminUserCreditRequest
}

func (f *fakeUserAdmin) AdminUsers(context.Context, console.AdminQuery) (creatorv1.AdminUserList, error) {
	return creatorv1.AdminUserList{Items: []creatorv1.AdminUserSummary{{User: "user:100"}}, Total: 1}, nil
}
func (f *fakeUserAdmin) AdminUser(_ context.Context, user string) (creatorv1.AdminUserDetail, error) {
	return creatorv1.AdminUserDetail{AdminUserSummary: creatorv1.AdminUserSummary{User: user}}, nil
}
func (f *fakeUserAdmin) AdminUserCredit(_ context.Context, req creatorv1.AdminUserCreditRequest) (creatorv1.AdminUserCreditReply, error) {
	f.credit = req
	return creatorv1.AdminUserCreditReply{}, nil
}
func (f *fakeUserAdmin) AdminUserPanel(_ context.Context, req creatorv1.AdminUserPanelRequest) (creatorv1.AdminUserPanelReply, error) {
	if req.User != "" {
		f.grant = req
		return creatorv1.AdminUserPanelReply{}, nil
	}
	if req.Operator != f.grant.Operator || req.Session != f.grant.Session || req.Instance != f.grant.Instance {
		return creatorv1.AdminUserPanelReply{}, errorsv1.New(errorsv1.CodeNotFound, "no grant")
	}
	return creatorv1.AdminUserPanelReply{User: f.grant.User, AdminURL: f.url}, nil
}

func TestAdminUserRoutesUseSessionAndRequireExplicitReadOnlyPanelGrant(t *testing.T) {
	h, old, _ := consoleHarness(t)
	f := &fakeUserAdmin{fakeConsole: old, url: h.up.URL}
	h.h.cfg.Console = f
	h.h.cfg.Admins = []int64{900, 901}
	h.h.cfg.UserPanelOperators = []int64{900}
	operator := h.login(900)
	otherSession := h.login(900)
	admin := h.login(901)
	customer := h.login(100)
	origin := map[string]string{"Origin": public}
	const user = "/api/admin/users/100"
	const authorize = user + "/bots/inst-c/panel"
	const panel = "/bots/inst-c/"

	expect(t, h.do("GET", "/api/admin/users", nil, nil, ""), http.StatusUnauthorized)
	expect(t, h.do("GET", user, customer, nil, ""), http.StatusForbidden)
	expect(t, h.do("GET", "/api/admin/users", admin, nil, ""), http.StatusOK)
	expect(t, h.do("GET", user, admin, nil, ""), http.StatusOK)
	expect(t, h.do("POST", user+"/credit", operator, nil, "{}"), http.StatusForbidden)
	expect(t, h.do("POST", user+"/credit", operator, origin, `{"amount_ton":"1","key":"stable-key-value","reason":"adjustment","operator":"user:1","user":"user:2"}`), http.StatusOK)
	if f.credit.Operator != "user:900" || f.credit.User != "user:100" {
		t.Fatalf("credit trusted browser identity: %+v", f.credit)
	}
	expect(t, h.do("GET", panel, operator, nil, ""), http.StatusNotFound)
	expect(t, h.do("POST", authorize, admin, origin, `{"reason":"support"}`), http.StatusForbidden)
	expect(t, h.do("POST", authorize, operator, nil, `{"reason":"support"}`), http.StatusForbidden)
	opened := h.do("POST", authorize, operator, origin, `{"reason":"support","operator":"user:1","user":"user:2"}`)
	expect(t, opened, http.StatusOK)
	if f.grant.Operator != "user:900" || f.grant.User != "user:100" || f.grant.Reason != "support" ||
		f.grant.Session == "" || strings.Contains(opened.Body.String(), f.url) {
		t.Fatalf("incorrect panel grant: %+v, %s", f.grant, opened.Body.String())
	}
	expect(t, h.do("GET", panel, otherSession, nil, ""), http.StatusNotFound)
	expect(t, h.do("GET", "/bots/inst-d/", operator, nil, ""), http.StatusNotFound)
	expect(t, h.do("POST", panel, operator, origin, "{}"), http.StatusNotFound)
	w := h.do("GET", panel, operator, nil, "")
	expect(t, w, http.StatusOK)
	got := decodeEcho(t, w)
	if len(got.Headers[panelv1.HeaderIdentity]) != 1 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("missing signed identity or cache control: %+v", got.Headers)
	}
	identity, err := panelv1.Verify(h.h.cfg.Key.Public().(ed25519.PublicKey), got.Headers[panelv1.HeaderIdentity][0], "inst-c", h.now)
	if err != nil || identity.TelegramID != 100 {
		t.Fatalf("wrong product identity: %+v %v", identity, err)
	}
	h.h.cfg.UserPanelOperators = nil
	expect(t, h.do("GET", panel, operator, nil, ""), http.StatusNotFound)
}
