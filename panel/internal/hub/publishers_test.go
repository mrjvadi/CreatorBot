package hub

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
)

// fakePublishers records what reached the service, as "name:detail".
type fakePublishers struct {
	fakeAds
	calls []string
}

func (f *fakePublishers) note(format string, a ...any) {
	f.calls = append(f.calls, fmt.Sprintf(format, a...))
}

func (f *fakePublishers) PublisherChats(_ context.Context, r adsv1.PublisherListRequest) (adsv1.PublisherChatList, error) {
	f.note("chats:%s/%s/%s/%d/%s", r.Kind, r.State, r.Query, r.Limit, r.Cursor)
	return adsv1.PublisherChatList{Total: 1, Items: []adsv1.PublisherChatRow{{Chat: publisherv1.Chat{ID: -1001, Title: "سینما"}}}}, nil
}
func (f *fakePublishers) PublisherChat(_ context.Context, id int64) (adsv1.PublisherChatDetail, error) {
	f.note("chat:%d", id)
	return adsv1.PublisherChatDetail{Chat: publisherv1.Chat{ID: id}}, nil
}
func (f *fakePublishers) PublisherReview(_ context.Context, r adsv1.PublisherDecide) (publisherv1.Chat, error) {
	f.note("review:%d/%t/%d/%s", r.ChatID, r.Approve, r.Rate.Minor, r.By)
	return publisherv1.Chat{ID: r.ChatID, State: publisherv1.StateActive}, nil
}
func (f *fakePublishers) PublisherUpdate(_ context.Context, r adsv1.PublisherUpdate) (publisherv1.Chat, error) {
	f.note("update:%d/%t/%s", r.ChatID, *r.Enabled, r.By)
	return publisherv1.Chat{ID: r.ChatID}, nil
}
func (f *fakePublishers) GroupTiers(context.Context) (adsv1.GroupTierTable, error) {
	return adsv1.GroupTierTable{Tiers: []adsv1.GroupTier{{Key: "a", MinScore: 0, Rate: adsv1.Money{Asset: "TON", Minor: 1}}}}, nil
}
func (f *fakePublishers) SaveGroupTiers(_ context.Context, t adsv1.GroupTierTable) (adsv1.GroupTierTable, error) {
	f.note("tiers:%d", len(t.Tiers))
	return t, nil
}
func (f *fakePublishers) Ban(_ context.Context, r adsv1.BanRequest) (adsv1.Ban, error) {
	f.note("ban:%s/%d/%t/%s", r.Target, r.ID, r.Void, r.By)
	return adsv1.Ban{Target: r.Target, ID: r.ID, Active: true}, nil
}
func (f *fakePublishers) Unban(_ context.Context, r adsv1.BanRequest) (adsv1.Ban, error) {
	f.note("unban:%s/%d", r.Target, r.ID)
	return adsv1.Ban{Target: r.Target, ID: r.ID}, nil
}
func (f *fakePublishers) Bans(_ context.Context, r adsv1.BansRequest) (adsv1.BanList, error) {
	f.note("bans:%s/%t", r.Target, r.Active)
	return adsv1.BanList{}, nil
}
func (f *fakePublishers) VerifySource(_ context.Context, r adsv1.VerifySourceRequest) (adsv1.SourceVerification, error) {
	f.note("source:%s/%d/%d", r.Source, r.Days, r.Recent)
	return adsv1.SourceVerification{Source: r.Source, Score: 71, Label: adsv1.LabelNormal}, nil
}
func (f *fakePublishers) VerifyUser(_ context.Context, r adsv1.VerifyUserRequest) (adsv1.UserVerification, error) {
	f.note("user:%d", r.User)
	return adsv1.UserVerification{User: r.User}, nil
}
func (f *fakePublishers) Audit(_ context.Context, r adsv1.AuditRequest) (adsv1.AuditPage, error) {
	f.note("audit:%s/%d/%s/%s/%t", r.By, r.ID, strings.Join(r.Kinds, "+"), r.Cursor, r.From.IsZero())
	return adsv1.AuditPage{}, nil
}
func (f *fakePublishers) MyChats(_ context.Context, user string) (adsv1.MyChatList, error) {
	f.note("mine:%s", user)
	return adsv1.MyChatList{ChannelBotURL: "https://t.me/ch_bot", Items: []adsv1.MyChat{{ID: -5, Title: "من"}}}, nil
}
func (f *fakePublishers) MyChatUpdate(_ context.Context, r adsv1.MyChatUpdate) (adsv1.MyChat, error) {
	f.note("mine.update:%s/%d/%s", r.User, r.ChatID, *r.Approval)
	return adsv1.MyChat{ID: r.ChatID}, nil
}
func (f *fakePublishers) MyEarnings(_ context.Context, user string) (adsv1.MyEarnings, error) {
	f.note("earnings:%s", user)
	return adsv1.MyEarnings{}, nil
}

func (f *fakePublishers) last() string { return f.calls[len(f.calls)-1] }

func TestPublisherOperatorRoutesRefuseCustomersAndCarryTheOperator(t *testing.T) {
	h, _, _ := consoleHarness(t)
	fp := &fakePublishers{}
	h.h.cfg.Ads = fp
	cust, op := h.login(100), h.login(900)

	gets := []string{
		"/api/admin/ads/publishers", "/api/admin/ads/publishers/-1001", "/api/admin/ads/publisher-tiers",
		"/api/admin/ads/bans", "/api/admin/ads/verify/source?source=chan:1", "/api/admin/ads/verify/user?user=7",
		"/api/admin/ads/audit?by=chat&id=-1001",
	}
	for _, p := range gets {
		expect(t, h.do("GET", p, cust, nil, ""), http.StatusForbidden)
		expect(t, h.do("GET", p, nil, nil, ""), http.StatusUnauthorized)
		expect(t, h.do("GET", p, op, nil, ""), 200)
	}
	posts := map[string]string{
		"/api/admin/ads/publishers/-1001/review": `{"approve":true,"rate":{"asset":"TON","minor":5}}`,
		"/api/admin/ads/publishers/-1001/update": `{"enabled":false}`,
		"/api/admin/ads/publisher-tiers":         `{"tiers":[{"key":"a","min_score":0,"rate":{"asset":"TON","minor":1}}]}`,
		"/api/admin/ads/ban":                     `{"target":"user","id":7}`,
		"/api/admin/ads/unban":                   `{"target":"user","id":7}`,
	}
	for p, body := range posts {
		expect(t, h.do("POST", p, cust, origin, body), http.StatusForbidden)
		expect(t, h.do("POST", p, op, origin, body), 200)
		// No Origin header: the CSRF check refuses even an operator.
		expect(t, h.do("POST", p, op, nil, body), http.StatusForbidden)
	}
	// Nothing a customer sent reached the service.
	for _, c := range fp.calls {
		if strings.Contains(c, "user:100") {
			t.Fatalf("customer call reached the service: %s", c)
		}
	}
}

func TestPublisherReviewBanAndAuditArguments(t *testing.T) {
	h, _, _ := consoleHarness(t)
	fp := &fakePublishers{}
	h.h.cfg.Ads = fp
	op := h.login(900)

	expect(t, h.do("POST", "/api/admin/ads/publishers/-1001/review", op, origin, `{"approve":true,"rate":{"asset":"TON","minor":5}}`), 200)
	if got := fp.last(); got != "review:-1001/true/5/user:900" {
		t.Fatal(got)
	}
	expect(t, h.do("POST", "/api/admin/ads/publishers/-1001/update", op, origin, `{"enabled":false}`), 200)
	if got := fp.last(); got != "update:-1001/false/user:900" {
		t.Fatal(got)
	}
	expect(t, h.do("POST", "/api/admin/ads/ban", op, origin, `{"target":"chat","id":-1001,"void":true}`), 200)
	if got := fp.last(); got != "ban:chat/-1001/true/user:900" {
		t.Fatal(got)
	}
	expect(t, h.do("GET", "/api/admin/ads/audit?by=user&id=7&kinds=join,leave&from=2026-12-01T00:00:00Z&cursor=c1", op, nil, ""), 200)
	if got := fp.last(); got != "audit:user/7/join+leave/c1/false" {
		t.Fatal(got)
	}
	expect(t, h.do("GET", "/api/admin/ads/publishers?kind=group&state=review&q=cin&limit=50", op, nil, ""), 200)
	if got := fp.last(); got != "chats:group/review/cin/50/" {
		t.Fatal(got)
	}
	// Malformed input is a 400 before the service is asked.
	n := len(fp.calls)
	expect(t, h.do("GET", "/api/admin/ads/audit?by=user&id=x", op, nil, ""), http.StatusBadRequest)
	expect(t, h.do("GET", "/api/admin/ads/audit?by=user&id=7&from=yesterday", op, nil, ""), http.StatusBadRequest)
	expect(t, h.do("GET", "/api/admin/ads/publishers?limit=-3", op, nil, ""), http.StatusBadRequest)
	expect(t, h.do("GET", "/api/admin/ads/publishers/x", op, nil, ""), http.StatusBadRequest)
	expect(t, h.do("GET", "/api/admin/ads/verify/user?user=abc", op, nil, ""), http.StatusBadRequest)
	// A table whose rates fall as the score rises is refused here.
	bad := `{"tiers":[{"key":"a","min_score":0,"rate":{"asset":"TON","minor":9}},{"key":"b","min_score":50,"rate":{"asset":"TON","minor":1}}]}`
	expect(t, h.do("POST", "/api/admin/ads/publisher-tiers", op, origin, bad), http.StatusBadRequest)
	if len(fp.calls) != n {
		t.Fatalf("a bad request reached the service: %v", fp.calls[n:])
	}
}

func TestOwnerPublisherRoutesActForTheSessionUserOnly(t *testing.T) {
	h, _, _ := consoleHarness(t)
	fp := &fakePublishers{}
	h.h.cfg.Ads = fp

	expect(t, h.do("GET", "/api/ads/publisher/chats", nil, nil, ""), http.StatusUnauthorized)
	w := h.do("GET", "/api/ads/publisher/chats", h.login(100), nil, "")
	expect(t, w, 200)
	if got := fp.last(); got != "mine:user:100" || !strings.Contains(w.Body.String(), "ch_bot") {
		t.Fatal(got, w.Body.String())
	}
	expect(t, h.do("GET", "/api/ads/publisher/earnings", h.login(200), nil, ""), 200)
	if got := fp.last(); got != "earnings:user:200" {
		t.Fatal(got)
	}
	// A body that names another user is ignored: the session decides.
	expect(t, h.do("POST", "/api/ads/publisher/chats/-5", h.login(100), origin, `{"approval":"auto","user":"user:999"}`), 200)
	if got := fp.last(); got != "mine.update:user:100/-5/auto" {
		t.Fatal(got)
	}
	expect(t, h.do("POST", "/api/ads/publisher/chats/-5", h.login(100), nil, `{"approval":"auto"}`), http.StatusForbidden)
}

func TestPublisherRoutesAreOffWithoutThePublishersClient(t *testing.T) {
	h, _, _ := consoleHarness(t)
	h.h.cfg.Ads = &fakeAds{}
	expect(t, h.do("GET", "/api/ads/publisher/chats", h.login(100), nil, ""), http.StatusServiceUnavailable)
	expect(t, h.do("GET", "/api/admin/ads/publishers", h.login(900), nil, ""), http.StatusServiceUnavailable)
}

func TestCreateCampaignCarriesThePublisherChoice(t *testing.T) {
	h, _, _ := consoleHarness(t)
	fa := &fakeAds{}
	h.h.cfg.Ads = fa
	body := `{"kind":"join","chat_id":-1001,"title":"T","join_url":"https://t.me/x","price_per_100":{"asset":"TON","minor":1},"key":"k","publishers":true,"post_hours":48}`
	expect(t, h.do("POST", "/api/ads/campaigns", h.login(100), origin, body), 200)
	if got := fa.created; got != "publishers=true/48" {
		t.Fatal(got)
	}
}
