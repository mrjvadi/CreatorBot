package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
)

type poolConsole struct {
	*fakeConsole
	added    memberv1.PoolAddRequest
	previews []memberv1.PoolRemoveRequest
	removed  []memberv1.PoolRemoveRequest
	suggest  []memberv1.PoolSuggestRequest
}

func (p *poolConsole) MemberBots(context.Context) (memberv1.PoolReply, error) {
	return memberv1.PoolReply{Manageable: true, Bots: []memberv1.PoolBot{{ID: 7, Username: "m7_bot", Source: memberv1.SourcePanel}}}, nil
}
func (p *poolConsole) MemberBotAdd(_ context.Context, r memberv1.PoolAddRequest) (memberv1.PoolActionReply, error) {
	p.added = r
	return memberv1.PoolActionReply{Bot: memberv1.PoolBot{ID: 7, Username: "m7_bot"}}, nil
}
func (p *poolConsole) MemberBotTest(context.Context, memberv1.PoolBotRequest) (memberv1.PoolActionReply, error) {
	return memberv1.PoolActionReply{}, nil
}
func (p *poolConsole) MemberBotPreview(_ context.Context, r memberv1.PoolRemoveRequest) (memberv1.PoolPreviewReply, error) {
	p.previews = append(p.previews, r)
	return memberv1.PoolPreviewReply{Risk: memberv1.PoolRisk{Chats: 2, CampaignChats: []int64{-100}, LockChats: 1}}, nil
}
func (p *poolConsole) MemberBotRemove(_ context.Context, r memberv1.PoolRemoveRequest) (memberv1.PoolActionReply, error) {
	p.removed = append(p.removed, r)
	return memberv1.PoolActionReply{}, nil
}
func (p *poolConsole) MemberBotSuggest(_ context.Context, r memberv1.PoolSuggestRequest) (memberv1.PoolActionReply, error) {
	p.suggest = append(p.suggest, r)
	return memberv1.PoolActionReply{}, nil
}

type campaignAds struct{ *fakeAds }

func (campaignAds) Campaigns(context.Context) (adsv1.CampaignList, error) {
	return adsv1.CampaignList{Items: []adsv1.Campaign{
		{ChatID: -100, Title: "Cinema", State: "active"},
		{ChatID: -200, Title: "Gone", State: "deleted"},
	}}, nil
}

func poolHarness(t *testing.T) (*harness, *poolConsole) {
	t.Helper()
	h, fc, _ := consoleHarness(t)
	pc := &poolConsole{fakeConsole: fc}
	h.h.cfg.Console = pc
	h.h.cfg.Ads = campaignAds{&fakeAds{}}
	return h, pc
}

func TestOnlyAnOwnerChangesTheMemberBotPoolAndTheActorComesFromTheSession(t *testing.T) {
	h, pc := poolHarness(t)
	owner, customer := h.login(900), h.login(100)
	const token = "123456:AAAAAAAAAAAAAAAAAAAAAAAAA"
	body := `{"token":"` + token + `","actor":1}`
	expect(t, h.do("POST", "/api/admin/member-bots", customer, origin, body), http.StatusForbidden)
	expect(t, h.do("POST", "/api/admin/member-bots", owner, nil, body), http.StatusForbidden)
	w := h.do("POST", "/api/admin/member-bots", owner, origin, body)
	expect(t, w, 200)
	if pc.added.Actor != 900 || pc.added.Token != token || strings.Contains(w.Body.String(), "AAAA") {
		t.Fatalf("added=%d body=%s", pc.added.Actor, w.Body.String())
	}
	w = h.do("GET", "/api/admin/member-bots", owner, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"manageable":true`) {
		t.Fatal(w.Body.String())
	}
	expect(t, h.do("POST", "/api/admin/member-bots/7/suggest", owner, origin, `{"enabled":true}`), 200)
	if s := pc.suggest[0]; s.BotID != 7 || !s.On || s.Actor != 900 {
		t.Fatalf("suggest=%+v", s)
	}
	expect(t, h.do("POST", "/api/admin/member-bots/x/test", owner, origin, `{}`), http.StatusBadRequest)
}

func TestRemovalNamesTheCampaignsThatWouldLoseTheirCover(t *testing.T) {
	h, pc := poolHarness(t)
	owner := h.login(900)
	w := h.do("GET", "/api/admin/member-bots/7/removal", owner, nil, "")
	expect(t, w, 200)
	got := w.Body.String()
	for _, want := range []string{`"campaigns":["Cinema"]`, `"campaigns_checked":true`, `"lock_chats":1`, `"chats":2`} {
		if !strings.Contains(got, want) {
			t.Fatalf("%s not in %s", want, got)
		}
	}
	if c := pc.previews[0].CampaignChats; len(c) != 1 || c[0] != -100 {
		t.Fatalf("campaign chats=%v (a deleted campaign is not running)", c)
	}
	expect(t, h.do("POST", "/api/admin/member-bots/7/remove", owner, origin, `{"confirm":true}`), 200)
	if r := pc.removed[0]; !r.Confirm || r.BotID != 7 || r.Actor != 900 || len(r.CampaignChats) != 1 {
		t.Fatalf("removed=%+v", r)
	}
}

type posterConsole struct {
	*poolConsole
	roles    []memberv1.PoolRolesRequest
	probed   []memberv1.PoolBotRequest
	switched []memberv1.PoolPosterRequest
}

func (p *posterConsole) MemberBotRoles(_ context.Context, r memberv1.PoolRolesRequest) (memberv1.PoolActionReply, error) {
	p.roles = append(p.roles, r)
	return memberv1.PoolActionReply{}, nil
}
func (p *posterConsole) MemberBotProbe(_ context.Context, r memberv1.PoolBotRequest) (memberv1.PoolProbeReply, error) {
	p.probed = append(p.probed, r)
	return memberv1.PoolProbeReply{GroupsReason: memberv1.ProbeNeedsStart}, nil
}
func (p *posterConsole) MemberPosterSwitch(_ context.Context, r memberv1.PoolPosterRequest) (memberv1.PoolPosterReply, error) {
	p.switched = append(p.switched, r)
	return memberv1.PoolPosterReply{On: r.On}, nil
}

func TestOnlyAnOwnerChangesWhatABotIsForAndSwitchesHelpers(t *testing.T) {
	h, pool := poolHarness(t)
	pc := &posterConsole{poolConsole: pool}
	h.h.cfg.Console = pc
	owner, customer := h.login(900), h.login(100)
	roles := "/api/admin/member-bots/7/roles"
	expect(t, h.do("POST", roles, customer, origin, `{"poster":true}`), http.StatusForbidden)
	expect(t, h.do("POST", roles, owner, nil, `{"poster":true}`), http.StatusForbidden)
	expect(t, h.do("POST", roles, owner, origin, `{"member":false,"poster":false}`), http.StatusBadRequest)
	expect(t, h.do("POST", roles, owner, origin, `{"member":true,"poster":true}`), 200)
	if r := pc.roles[0]; r.BotID != 7 || r.Actor != 900 || !r.Member || !r.Poster {
		t.Fatalf("roles=%+v", r)
	}
	w := h.do("POST", "/api/admin/member-bots/7/probe", owner, origin, `{}`)
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"groups_reason":"needs_start"`) {
		t.Fatal(w.Body.String())
	}
	expect(t, h.do("POST", "/api/admin/member-bots/poster", owner, origin, `{"on":false}`), 200)
	if s := pc.switched[0]; s.On || s.Actor != 900 {
		t.Fatalf("switch=%+v", s)
	}
	// A new bot may be added as a helper only.
	expect(t, h.do("POST", "/api/admin/member-bots", owner, origin,
		`{"token":"123456:AAAAAAAAAAAAAAAAAAAAAAAAA","poster":true,"no_member":true}`), 200)
	if !pc.added.Poster || !pc.added.NoMember {
		t.Fatalf("added poster=%t no_member=%t", pc.added.Poster, pc.added.NoMember)
	}
}
