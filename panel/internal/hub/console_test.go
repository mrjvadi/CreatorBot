package hub

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	walletv1 "github.com/mrjvadi/platform-contracts/wallet/v1"

	"github.com/mrjvadi/panel/internal/session"
	"github.com/mrjvadi/panel/internal/telegram"
)

// ── fakes ──────────────────────────────────────────────────────────────────

type fakeConsole struct {
	purchases []creatorv1.PurchaseRequest
	renewals  []creatorv1.RenewRequest
	topups    []creatorv1.TopupRequest
	decided   []creatorv1.DecideTopup
	slots     []creatorv1.SetSlots
	refuse    *errorsv1.Error
	domainOps []string
	domainErr error
}

func (f *fakeConsole) Catalog(context.Context) (creatorv1.Catalog, error) {
	return creatorv1.Catalog{Products: []creatorv1.Product{{ID: "p", Slug: "uploader", Title: "Uploader", Plans: []creatorv1.Plan{{ID: "plan_free", Free: true, PlatformSlots: 1}}}}}, nil
}
func (f *fakeConsole) Purchase(_ context.Context, r creatorv1.PurchaseRequest) (creatorv1.Purchase, error) {
	f.purchases = append(f.purchases, r)
	if f.refuse != nil {
		return creatorv1.Purchase{}, f.refuse
	}
	return creatorv1.Purchase{ID: "pur_1", State: "held", User: r.User, Username: r.Username, Title: r.Title}, nil
}
func (f *fakeConsole) Purchases(context.Context, string) (creatorv1.PurchaseList, error) {
	return creatorv1.PurchaseList{Items: []creatorv1.Purchase{}}, nil
}
func (f *fakeConsole) Instances(_ context.Context, user string) (creatorv1.InstanceList, error) {
	if user != "user:100" {
		return creatorv1.InstanceList{Items: []creatorv1.Instance{}}, nil
	}
	return creatorv1.InstanceList{Items: []creatorv1.Instance{{ID: "inst-c", User: user, Username: "cbot", Health: "healthy", AdminURL: "http://10.0.0.1:8081", PlatformSlots: 1, Free: true}}, Total: 1}, nil
}
func (f *fakeConsole) Instance(_ context.Context, id, user string) (creatorv1.Instance, error) {
	if id != "inst-c" || user != "user:100" {
		return creatorv1.Instance{}, errorsv1.New(errorsv1.CodeNotFound, "instance: not found")
	}
	return creatorv1.Instance{ID: "inst-c", User: user, Username: "cbot", Health: "healthy", AdminURL: "http://10.0.0.1:8081"}, nil
}
func (f *fakeConsole) Renew(_ context.Context, r creatorv1.RenewRequest) (creatorv1.Purchase, error) {
	f.renewals = append(f.renewals, r)
	return creatorv1.Purchase{ID: "ren_1", Kind: "renewal", State: "held"}, nil
}
func (f *fakeConsole) Topup(_ context.Context, r creatorv1.TopupRequest) (creatorv1.Topup, error) {
	f.topups = append(f.topups, r)
	return creatorv1.Topup{ID: 5, State: "pending", Amount: r.Amount}, nil
}
func (f *fakeConsole) Topups(context.Context, string) (creatorv1.TopupList, error) {
	return creatorv1.TopupList{}, nil
}
func (f *fakeConsole) Balance(context.Context, string) (walletv1.BalanceReply, error) {
	return walletv1.BalanceReply{}, nil
}
func (f *fakeConsole) Domains(_ context.Context, id, user string) (creatorv1.DomainList, error) {
	if id != "inst-c" || user != "user:100" {
		return creatorv1.DomainList{}, errorsv1.New(errorsv1.CodeNotFound, "instance: not found")
	}
	return creatorv1.DomainList{Items: []creatorv1.Domain{{Host: "bot-c.bots.test", Kind: creatorv1.DomainDefault, State: creatorv1.DomainActive}}}, nil
}
func (f *fakeConsole) domainOp(op, user, id, host string) (creatorv1.Domain, error) {
	f.domainOps = append(f.domainOps, op+":"+user+":"+id+":"+host)
	if f.domainErr != nil {
		return creatorv1.Domain{}, f.domainErr
	}
	return creatorv1.Domain{Host: host, Instance: id, Kind: creatorv1.DomainCustom, State: creatorv1.DomainPending, TXTName: "_platform-verify." + host, TXTValue: "pv1-x", Target: "edge.bots.test"}, nil
}
func (f *fakeConsole) DomainAdd(_ context.Context, user, id, host string) (creatorv1.Domain, error) {
	return f.domainOp("add", user, id, host)
}
func (f *fakeConsole) DomainVerify(_ context.Context, user, id, host string) (creatorv1.Domain, error) {
	return f.domainOp("verify", user, id, host)
}
func (f *fakeConsole) DomainRemove(_ context.Context, user, id, host string) (creatorv1.Domain, error) {
	return f.domainOp("remove", user, id, host)
}
func (f *fakeConsole) DomainMain(_ context.Context, user, id, host string) (creatorv1.Domain, error) {
	return f.domainOp("main", user, id, host)
}
func (f *fakeConsole) AdminStats(context.Context) (creatorv1.Stats, error) {
	return creatorv1.Stats{Instances: 3}, nil
}
func (f *fakeConsole) AdminInstances(context.Context, int, int) (creatorv1.InstanceList, error) {
	return creatorv1.InstanceList{}, nil
}
func (f *fakeConsole) AdminPurchases(context.Context, int, int) (creatorv1.PurchaseList, error) {
	return creatorv1.PurchaseList{}, nil
}
func (f *fakeConsole) AdminServers(context.Context) (creatorv1.ServerList, error) {
	return creatorv1.ServerList{}, nil
}
func (f *fakeConsole) AdminTopups(context.Context, bool) (creatorv1.TopupList, error) {
	return creatorv1.TopupList{}, nil
}
func (f *fakeConsole) AdminTopupDecide(_ context.Context, id int64, approve bool, by, note string) (creatorv1.Topup, error) {
	f.decided = append(f.decided, creatorv1.DecideTopup{ID: id, Approve: approve, By: by, Note: note})
	return creatorv1.Topup{ID: id, State: "approved"}, nil
}
func (f *fakeConsole) AdminSlots(_ context.Context, id string, n int) (creatorv1.Instance, error) {
	f.slots = append(f.slots, creatorv1.SetSlots{Instance: id, Slots: n})
	if n < 0 || n > 10 {
		return creatorv1.Instance{}, errorsv1.New(errorsv1.CodeInvalidArgument, "slots must be 0 to 10").WithReason("slots_range")
	}
	return creatorv1.Instance{ID: id, PlatformSlots: n}, nil
}

type fakeTelegram struct{ seen []string }

func (f *fakeTelegram) GetMe(_ context.Context, token string) (telegram.Me, error) {
	f.seen = append(f.seen, token)
	if strings.HasPrefix(token, "bad") {
		return telegram.Me{}, telegram.ErrBadToken{Description: "Unauthorized"}
	}
	return telegram.Me{ID: 42, Username: "myfilesbot", Title: "My Files"}, nil
}

const validToken = "123456:ABCDEFghijklmnopqrstuvwxyz0123456789_-"

func consoleHarness(t *testing.T) (*harness, *fakeConsole, *fakeTelegram) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	sessions, _ := session.New([]byte(strings.Repeat("s", 32)), true)
	fc := &fakeConsole{}
	ft := &fakeTelegram{}
	hs := &harness{t: t, now: time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC), up: upstream(t)}
	h, err := New(Config{PublicURL: public, BotToken: botToken, BotUsername: "hubbot", Key: priv,
		Console: fc, Telegram: ft, Admins: []int64{900}},
		sessions, &fakeDir{}, func() time.Time { return hs.now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	hs.h = h
	return hs, fc, ft
}

var origin = map[string]string{"Origin": public, "Content-Type": "application/json"}

// ── tests ──────────────────────────────────────────────────────────────────

func TestMeSaysWhoIsAdmin(t *testing.T) {
	h, _, _ := consoleHarness(t)
	w := h.do("GET", "/api/me", h.login(100), nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"admin":false`) || !strings.Contains(w.Body.String(), `"console":true`) {
		t.Fatal(w.Body.String())
	}
	w = h.do("GET", "/api/me", h.login(900), nil, "")
	if !strings.Contains(w.Body.String(), `"admin":true`) {
		t.Fatal(w.Body.String())
	}
}

func TestConsoleNeedsLoginAndHidesAdminAddresses(t *testing.T) {
	h, _, _ := consoleHarness(t)
	expect(t, h.do("GET", "/api/instances", nil, nil, ""), http.StatusUnauthorized)

	w := h.do("GET", "/api/instances", h.login(100), nil, "")
	expect(t, w, 200)
	body := w.Body.String()
	if strings.Contains(body, "10.0.0.1") || !strings.Contains(body, `"panel":"/bots/inst-c/"`) || !strings.Contains(body, `"ready":true`) || !strings.Contains(body, `"username":"cbot"`) {
		t.Fatalf("instances: %s", body)
	}
	expect(t, h.do("GET", "/api/instances/inst-c", h.login(200), nil, ""), http.StatusNotFound)
	expect(t, h.do("GET", "/api/instances/inst-c", h.login(100), nil, ""), http.StatusOK)
}

func TestNewBotChecksTheTokenAndBuysWithIt(t *testing.T) {
	h, fc, ft := consoleHarness(t)
	c := h.login(100)

	// Cross-site POSTs are refused before anything is read.
	expect(t, h.do("POST", "/api/instances", c, map[string]string{"Origin": "https://evil.example"}, `{}`), http.StatusForbidden)

	w := h.do("POST", "/api/instances", c, origin, `{"plan":"plan_free","key":"form-1","bot_token":"nonsense"}`)
	expect(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), `"reason":"bad_token"`) || len(ft.seen) != 0 {
		t.Fatalf("malformed token: %s (telegram asked: %v)", w.Body.String(), ft.seen)
	}

	w = h.do("POST", "/api/instances", c, origin, `{"plan":"plan_free","key":"form-1","bot_token":"`+validToken+`","title":"  "}`)
	expect(t, w, 200)
	if len(fc.purchases) != 1 {
		t.Fatal("no purchase")
	}
	p := fc.purchases[0]
	if p.User != "user:100" || p.Plan != "plan_free" || p.Key != "form-1" || p.Username != "myfilesbot" || p.Title != "My Files" {
		t.Fatalf("purchase: %+v", p)
	}
	var settings map[string]string
	_ = json.Unmarshal(p.Settings, &settings)
	if settings["bot_token"] != validToken {
		t.Fatalf("settings: %s", p.Settings)
	}
	if strings.Contains(w.Body.String(), validToken) {
		t.Fatal("the token was echoed to the browser")
	}

	// Creator's refusal reaches the browser with its reason.
	fc.refuse = errorsv1.New(errorsv1.CodeFailedPrecondition, "purchase pur_0 of this plan is still in progress").WithReason("purchase_in_flight")
	w = h.do("POST", "/api/instances", c, origin, `{"plan":"plan_free","key":"form-2","bot_token":"`+validToken+`"}`)
	expect(t, w, http.StatusConflict)
	if !strings.Contains(w.Body.String(), `"reason":"purchase_in_flight"`) {
		t.Fatal(w.Body.String())
	}
}

func TestRenewTopupAndAdmin(t *testing.T) {
	h, fc, _ := consoleHarness(t)
	c := h.login(100)

	expect(t, h.do("POST", "/api/instances/inst-c/renew", c, origin, `{"key":"r1"}`), 200)
	if len(fc.renewals) != 1 || fc.renewals[0].User != "user:100" || fc.renewals[0].Instance != "inst-c" || fc.renewals[0].Key != "r1" {
		t.Fatalf("renewals: %+v", fc.renewals)
	}

	w := h.do("POST", "/api/wallet/topup", c, origin, `{"asset":"TON","minor":5000000000,"method":"card","reference":"x"}`)
	expect(t, w, 200)
	if len(fc.topups) != 1 || fc.topups[0].Amount.Minor != 5_000_000_000 || fc.topups[0].User != "user:100" {
		t.Fatalf("topups: %+v", fc.topups)
	}
	expect(t, h.do("GET", "/api/wallet", c, nil, ""), 200)

	// Admin endpoints are for admins.
	expect(t, h.do("GET", "/api/admin/stats", c, nil, ""), http.StatusForbidden)
	a := h.login(900)
	w = h.do("GET", "/api/admin/stats", a, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"instances":3`) {
		t.Fatal(w.Body.String())
	}
	expect(t, h.do("POST", "/api/admin/topups/5", a, origin, `{"approve":true,"note":"ok"}`), 200)
	if len(fc.decided) != 1 || fc.decided[0].By != "user:900" || !fc.decided[0].Approve || fc.decided[0].ID != 5 {
		t.Fatalf("decided: %+v", fc.decided)
	}
	expect(t, h.do("POST", "/api/admin/instances/inst-c/slots", a, origin, `{"slots":2}`), 200)
	// Zero is a number like any other; creator refuses what is out of range.
	expect(t, h.do("POST", "/api/admin/instances/inst-c/slots", a, origin, `{"slots":0}`), 200)
	w = h.do("POST", "/api/admin/instances/inst-c/slots", a, origin, `{"slots":11}`)
	expect(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "slots_range") {
		t.Fatal(w.Body.String())
	}
}

func TestServerPlacementRequiresAdminAndExplicitState(t *testing.T) {
	h, _, _ := consoleHarness(t)
	path := "/api/admin/servers/srv-1/placement"
	expect(t, h.do("POST", path, h.login(100), origin, `{"paused":true,"reason":"maintenance"}`), http.StatusForbidden)
	admin := h.login(900)
	expect(t, h.do("POST", path, admin, origin, `{"reason":"maintenance"}`), http.StatusBadRequest)
	expect(t, h.do("POST", path, admin, origin, `{"paused":true,"reason":"maintenance"}`), http.StatusOK)
}

// ── ads ────────────────────────────────────────────────────────────────────

type fakeAds struct {
	setCats []string
	saved   []adsv1.Campaign
	mine    []adsv1.Campaign
	keys    []string
	created string
	actions []string

	savedBy, savedButtons string
}

func (f *fakeAds) Categories(context.Context) (adsv1.CategoryList, error) {
	return adsv1.CategoryList{Items: []adsv1.Category{{ID: "general", Title: "General", RateBps: 10000}, {ID: "adult", Title: "Adult", RateBps: 4000}}}, nil
}
func (f *fakeAds) AdsInstance(_ context.Context, id, user string) (adsv1.Instance, error) {
	if id != "inst-c" || user != "user:100" {
		return adsv1.Instance{}, errorsv1.New(errorsv1.CodeNotFound, "bot: not found")
	}
	return adsv1.Instance{Instance: id, Category: "general", RateBps: 10000, Joined: 12, Inside: 9, EarnedTotal: adsv1.Money{Asset: "CREDIT", Minor: 5000}}, nil
}
func (f *fakeAds) SetCategory(_ context.Context, id, cat, user string) (adsv1.Instance, error) {
	f.setCats = append(f.setCats, id+"="+cat+"@"+user)
	return adsv1.Instance{Instance: id, Category: cat}, nil
}
func (f *fakeAds) Settlements(context.Context, string, string, int) (adsv1.SettlementList, error) {
	return adsv1.SettlementList{}, nil
}
func (f *fakeAds) SaveCategory(_ context.Context, c adsv1.Category) (adsv1.Category, error) {
	return c, nil
}
func (f *fakeAds) Campaigns(context.Context) (adsv1.CampaignList, error) {
	return adsv1.CampaignList{}, nil
}
func (f *fakeAds) SaveCampaign(_ context.Context, c adsv1.Campaign) (adsv1.Campaign, error) {
	f.saved = append(f.saved, c)
	c.ID = 7
	return c, nil
}
func (f *fakeAds) AdsSettings(context.Context) (adsv1.Settings, error) {
	return adsv1.Settings{FeeBps: 1500, Asset: "CREDIT"}, nil
}
func (f *fakeAds) SaveAdsSettings(_ context.Context, s adsv1.Settings, by string) (adsv1.Settings, error) {
	f.savedBy, f.savedButtons = by, s.PlatformButtons
	return s, nil
}
func (f *fakeAds) AdsStats(context.Context) (adsv1.Stats, error) {
	return adsv1.Stats{Campaigns: 2}, nil
}
func (f *fakeAds) SettleNow(context.Context) (adsv1.SettleReply, error) {
	return adsv1.SettleReply{Settlements: 1}, nil
}
func (f *fakeAds) ReleaseSettlement(_ context.Context, id int64) (adsv1.Settlement, error) {
	f.actions = append(f.actions, fmt.Sprintf("release:%d", id))
	return adsv1.Settlement{ID: id, State: "paid"}, nil
}
func (f *fakeAds) VoidSettlement(_ context.Context, id int64) (adsv1.Settlement, error) {
	f.actions = append(f.actions, fmt.Sprintf("void:%d", id))
	return adsv1.Settlement{ID: id, State: "voided"}, nil
}
func (f *fakeAds) MyCampaigns(_ context.Context, user string) (adsv1.CampaignList, error) {
	var out adsv1.CampaignList
	for _, c := range f.mine {
		if c.Advertiser == user {
			out.Items = append(out.Items, c)
		}
	}
	return out, nil
}
func (f *fakeAds) CreateCampaign(_ context.Context, req adsv1.CreateCampaign) (adsv1.Campaign, error) {
	if req.Caller.ServiceID != "" {
		return adsv1.Campaign{}, errorsv1.New(errorsv1.CodeInternal, "the hub must not set the caller")
	}
	c := adsv1.Campaign{ID: int64(len(f.mine) + 1), ChatID: req.ChatID, Title: req.Title, JoinURL: req.JoinURL, PricePer100: req.PricePer100, Advertiser: req.User, State: "pending"}
	f.mine = append(f.mine, c)
	f.keys = append(f.keys, req.Key)
	f.created = fmt.Sprintf("publishers=%t/%d", req.Publishers, req.PostHours)
	return c, nil
}
func (f *fakeAds) FundCampaign(_ context.Context, req adsv1.FundCampaign) (adsv1.Campaign, error) {
	f.keys = append(f.keys, req.Key)
	for i, c := range f.mine {
		if c.ID == req.ID && c.Advertiser == req.User {
			f.mine[i].Budget = adsv1.Money{Asset: req.Amount.Asset, Minor: c.Budget.Minor + req.Amount.Minor}
			return f.mine[i], nil
		}
	}
	return adsv1.Campaign{}, errorsv1.New(errorsv1.CodeNotFound, "campaign: not found")
}
func (f *fakeAds) PauseCampaign(_ context.Context, id int64, user string) (adsv1.Campaign, error) {
	f.actions = append(f.actions, fmt.Sprintf("pause:%d@%s", id, user))
	return adsv1.Campaign{ID: id, State: "paused"}, nil
}
func (f *fakeAds) DeleteCampaign(_ context.Context, id int64, user string) (adsv1.Campaign, error) {
	f.actions = append(f.actions, fmt.Sprintf("delete:%d@%s", id, user))
	return adsv1.Campaign{ID: id, State: "deleted"}, nil
}
func (f *fakeAds) DecideCampaign(_ context.Context, id int64, approve bool, by, note string) (adsv1.Campaign, error) {
	f.actions = append(f.actions, fmt.Sprintf("decide:%d:%v:%s:%s", id, approve, by, note))
	return adsv1.Campaign{ID: id, State: "active"}, nil
}

func (f *fakeAds) CampaignReadiness(_ context.Context, id int64, user string, recheck bool) (adsv1.Readiness, error) {
	f.actions = append(f.actions, fmt.Sprintf("readiness:%d@%s:%v", id, user, recheck))
	for _, c := range f.mine {
		if c.ID == id && (user == "" || c.Advertiser == user) {
			return adsv1.Readiness{ID: id, State: adsv1.ReadinessNeeds, Bots: []adsv1.MemberBot{{Username: "m1_bot", AddURL: "https://t.me/m1_bot?startchannel&admin=invite_users"}}}, nil
		}
	}
	return adsv1.Readiness{}, errorsv1.New(errorsv1.CodeNotFound, "campaign: not found")
}
func (f *fakeAds) MemberPool(context.Context) (adsv1.MemberPool, error) {
	return adsv1.MemberPool{Bots: []adsv1.PoolBot{{Username: "m1_bot", Chats: 3, ChecksPerHour: 40, Healthy: true}}}, nil
}

func TestAdsEndpoints(t *testing.T) {
	h, _, _ := consoleHarness(t)
	fa := &fakeAds{}
	h.h.cfg.Ads = fa
	c := h.login(100)

	w := h.do("GET", "/api/instances/inst-c/ads", c, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"inside":9`) {
		t.Fatal(w.Body.String())
	}
	expect(t, h.do("GET", "/api/instances/inst-c/ads", h.login(200), nil, ""), http.StatusNotFound)
	// The renter has no way to set the category; the operator does.
	expect(t, h.do("POST", "/api/instances/inst-c/category", c, origin, `{"category":"adult"}`), http.StatusNotFound)
	expect(t, h.do("GET", "/api/ads/categories", c, nil, ""), 200)

	expect(t, h.do("GET", "/api/admin/ads/stats", c, nil, ""), http.StatusForbidden)
	a := h.login(900)
	expect(t, h.do("GET", "/api/admin/ads/stats", a, nil, ""), 200)
	expect(t, h.do("POST", "/api/admin/ads/campaigns", a, origin, `{"chat_id":-5,"title":"Cinema","join_url":"https://t.me/+c","price_per_100":{"asset":"TON","minor":2000},"active":true}`), 200)
	if len(fa.saved) != 1 || fa.saved[0].PricePer100.Minor != 2000 {
		t.Fatalf("saved: %+v", fa.saved)
	}
	expect(t, h.do("POST", "/api/admin/instances/inst-c/category", a, origin, `{"category":"general"}`), 200)
	if len(fa.setCats) != 1 || fa.setCats[0] != "inst-c=general@" {
		t.Fatalf("operator set: %v", fa.setCats)
	}
	expect(t, h.do("POST", "/api/admin/ads/settle", a, origin, `{}`), 200)
	expect(t, h.do("POST", "/api/admin/ads/settlements/9/release", a, origin, `{}`), 200)
	expect(t, h.do("POST", "/api/admin/ads/settlements/9/void", c, origin, `{}`), http.StatusForbidden)
	expect(t, h.do("POST", "/api/admin/ads/settlements/x/void", a, origin, `{}`), http.StatusBadRequest)
	if fmt.Sprint(fa.actions) != "[release:9]" {
		t.Fatalf("actions: %v", fa.actions)
	}
}

func TestAdvertiserEndpoints(t *testing.T) {
	h, _, _ := consoleHarness(t)
	fa := &fakeAds{}
	h.h.cfg.Ads = fa
	c := h.login(100)

	// Propose: the session decides who the advertiser is, the browser
	// supplies the key, and the hub never sets the caller (the client does).
	w := h.do("POST", "/api/ads/campaigns", c, origin, `{"chat_id":-5,"title":"Cinema","join_url":"https://t.me/+c","price_per_100":{"asset":"TON","minor":2000},"key":"k1"}`)
	expect(t, w, 200)
	if len(fa.mine) != 1 || fa.mine[0].Advertiser != "user:100" || fa.keys[0] != "k1" {
		t.Fatalf("create: %+v %v", fa.mine, fa.keys)
	}
	w = h.do("GET", "/api/ads/campaigns", c, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"title":"Cinema"`) {
		t.Fatal(w.Body.String())
	}
	if w := h.do("GET", "/api/ads/campaigns", h.login(200), nil, ""); strings.Contains(w.Body.String(), "Cinema") {
		t.Fatal("another user saw the campaign")
	}
	// Fund, keyed; a stranger's fund is not found.
	expect(t, h.do("POST", "/api/ads/campaigns/1/fund", c, origin, `{"amount":{"asset":"CREDIT","minor":500},"key":"f1"}`), 200)
	if fa.mine[0].Budget.Minor != 500 || fa.keys[1] != "f1" {
		t.Fatalf("fund: %+v %v", fa.mine[0], fa.keys)
	}
	expect(t, h.do("POST", "/api/ads/campaigns/1/fund", h.login(200), origin, `{"amount":{"asset":"CREDIT","minor":500},"key":"f2"}`), http.StatusNotFound)
	expect(t, h.do("POST", "/api/ads/campaigns/x/fund", c, origin, `{}`), http.StatusBadRequest)
	// Pause and delete carry the user; decide is admin-only and carries who decided.
	expect(t, h.do("POST", "/api/ads/campaigns/1/pause", c, origin, `{}`), 200)
	expect(t, h.do("POST", "/api/ads/campaigns/1/delete", c, origin, `{}`), 200)
	expect(t, h.do("POST", "/api/admin/ads/campaigns/1/decide", c, origin, `{"approve":true}`), http.StatusForbidden)
	expect(t, h.do("POST", "/api/admin/ads/campaigns/1/decide", h.login(900), origin, `{"approve":false,"note":"no"}`), 200)
	expect(t, h.do("POST", "/api/admin/ads/campaigns/1/pause", h.login(900), origin, `{}`), 200)
	expect(t, h.do("POST", "/api/admin/ads/campaigns/1/delete", c, origin, `{}`), http.StatusForbidden)
	want := []string{"pause:1@user:100", "delete:1@user:100", "decide:1:false:user:900:no", "pause:1@"}
	if fmt.Sprint(fa.actions) != fmt.Sprint(want) {
		t.Fatalf("actions: %v", fa.actions)
	}
}

func TestThePlatformButtonsPassThroughAndALinkIsIgnored(t *testing.T) {
	h, _, _ := consoleHarness(t)
	fa := &fakeAds{}
	h.h.cfg.Ads = fa
	c, a := h.login(100), h.login(900)

	// Only an operator, and the audit log gets the session's id.
	body := `{"asset":"TON","fee_bps":1,"tiers":[],"platform_buttons":"off"}`
	expect(t, h.do("POST", "/api/admin/ads/settings", c, origin, body), http.StatusForbidden)
	expect(t, h.do("POST", "/api/admin/ads/settings", a, origin, body), 200)
	if fa.savedBy != "user:900" || fa.savedButtons != "off" {
		t.Fatalf("saved: %q %q", fa.savedBy, fa.savedButtons)
	}
	// An older page does not send the mode: the hub invents none.
	expect(t, h.do("POST", "/api/admin/ads/settings", a, origin, `{"asset":"TON","fee_bps":1,"tiers":[]}`), 200)
	if fa.savedButtons != "" {
		t.Fatalf("invented mode %q", fa.savedButtons)
	}
	// An older page still sends a link: accepted, and not passed on.
	expect(t, h.do("POST", "/api/ads/campaigns", c, origin, `{"chat_id":-5,"title":"t","join_url":"https://t.me/+mine","join_link_source":"own","price_per_100":{"asset":"TON","minor":1},"key":"l1"}`), 200)
	if fa.mine[len(fa.mine)-1].JoinURL != "" {
		t.Fatalf("link passed on: %q", fa.mine[len(fa.mine)-1].JoinURL)
	}
}

func TestDomainEndpoints(t *testing.T) {
	h, fc, _ := consoleHarness(t)
	c := h.login(100)

	// login, owner and same-origin rules
	expect(t, h.do("GET", "/api/bots/inst-c/domains", nil, nil, ""), http.StatusUnauthorized)
	expect(t, h.do("GET", "/api/bots/inst-c/domains", h.login(200), nil, ""), http.StatusNotFound)
	w := h.do("GET", "/api/bots/inst-c/domains", c, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"host":"bot-c.bots.test"`) {
		t.Fatal(w.Body.String())
	}
	expect(t, h.do("POST", "/api/bots/inst-c/domains", c, nil, `{"host":"a.example.com"}`), http.StatusForbidden)
	expect(t, h.do("DELETE", "/api/bots/inst-c/domains/a.example.com", c, nil, ""), http.StatusForbidden)

	// add normalises the host and names the person from the session
	w = h.do("POST", "/api/bots/inst-c/domains", c, origin, `{"host":" Shop.Example.COM "}`)
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"txt_value":"pv1-x"`) {
		t.Fatal(w.Body.String())
	}
	expect(t, h.do("POST", "/api/bots/inst-c/domains/shop.example.com/verify", c, origin, ``), 200)
	expect(t, h.do("POST", "/api/bots/inst-c/domains/shop.example.com/main", c, nil, ``), http.StatusForbidden)
	expect(t, h.do("POST", "/api/bots/inst-c/domains/shop.example.com/main", nil, origin, ``), http.StatusUnauthorized)
	expect(t, h.do("POST", "/api/bots/inst-c/domains/shop.example.com/main", c, origin, ``), 200)
	expect(t, h.do("POST", "/api/bots/inst-c/domains/a%2Fb.example.com/main", c, origin, ``), http.StatusBadRequest)
	expect(t, h.do("DELETE", "/api/bots/inst-c/domains/shop.example.com", c, origin, ``), 200)
	if got := strings.Join(fc.domainOps, " "); got != "add:user:100:inst-c:shop.example.com verify:user:100:inst-c:shop.example.com main:user:100:inst-c:shop.example.com remove:user:100:inst-c:shop.example.com" {
		t.Fatalf("ops: %s", got)
	}

	// shapes that are not a bare host never reach creator
	n := len(fc.domainOps)
	for _, bad := range []string{`https://a.example.com`, `a.example.com/x`, `*.example.com`, `a.example.com:443`, ``, `localhost`} {
		w = h.do("POST", "/api/bots/inst-c/domains", c, origin, `{"host":"`+bad+`"}`)
		expect(t, w, http.StatusBadRequest)
		if !strings.Contains(w.Body.String(), `"reason":"invalid_host"`) {
			t.Fatalf("%q: %s", bad, w.Body.String())
		}
	}
	if len(fc.domainOps) != n {
		t.Fatal("a bad host reached creator")
	}
}

func TestDomainRefusalsKeepAStableReason(t *testing.T) {
	h, fc, _ := consoleHarness(t)
	c := h.login(100)
	cases := []struct {
		err    error
		status int
		reason string
	}{
		{errorsv1.New(errorsv1.CodeFailedPrecondition, "custom domains are not enabled").WithDetail(errorsv1.DetailReason, "domains_disabled"), http.StatusConflict, "domains_disabled"},
		{errorsv1.New(errorsv1.CodeFailedPrecondition, "limit").WithDetail(errorsv1.DetailReason, "domain_limit"), http.StatusConflict, "domain_limit"},
		{errorsv1.New(errorsv1.CodeConflict, "taken").WithDetail(errorsv1.DetailReason, "host_taken"), http.StatusConflict, "host_taken"},
		{errorsv1.New(errorsv1.CodeInvalidArgument, "names under x belong to the platform").WithDetail(errorsv1.DetailReason, "host_not_allowed"), http.StatusBadRequest, "host_not_allowed"},
		{errorsv1.New(errorsv1.CodeNotFound, "no such host").WithDetail(errorsv1.DetailReason, "unknown_host"), http.StatusNotFound, "unknown_host"},
		{errorsv1.New(errorsv1.CodeFailedPrecondition, "host is not active").WithDetail(errorsv1.DetailReason, "not_active"), http.StatusConflict, "not_active"},
		{errorsv1.New(errorsv1.CodeFailedPrecondition, "plan has no domains").WithDetail(errorsv1.DetailReason, "plan_no_domains"), http.StatusConflict, "plan_no_domains"},
	}
	for _, tc := range cases {
		fc.domainErr = tc.err
		w := h.do("POST", "/api/bots/inst-c/domains", c, origin, `{"host":"a.example.com"}`)
		expect(t, w, tc.status)
		if !strings.Contains(w.Body.String(), `"reason":"`+tc.reason+`"`) {
			t.Fatalf("%s: %s", tc.reason, w.Body.String())
		}
	}
	// an unknown reason or a crash reveals nothing
	fc.domainErr = errorsv1.New(errorsv1.CodeInternal, "pq: connection refused at 10.1.2.3").WithDetail(errorsv1.DetailReason, "secret_thing")
	w := h.do("POST", "/api/bots/inst-c/domains/a.example.com/verify", c, origin, ``)
	if strings.Contains(w.Body.String(), "10.1.2.3") || strings.Contains(w.Body.String(), "secret_thing") {
		t.Fatalf("leak: %s", w.Body.String())
	}
}

func (f *fakeConsole) AdminServerPlacement(_ context.Context, _ creatorv1.SetServerPlacement) (creatorv1.ServerPlacement, error) {
	return creatorv1.ServerPlacement{Saved: true}, nil
}

func TestCampaignReadinessIsOwnerCheckedForCustomersAndOperatorOnlyForAdmins(t *testing.T) {
	h, _, _ := consoleHarness(t)
	fa := &fakeAds{mine: []adsv1.Campaign{{ID: 1, Advertiser: "user:100", Title: "Cinema", State: "pending"}}}
	h.h.cfg.Ads = fa
	c := h.login(100)
	w := h.do("GET", "/api/ads/campaigns/1/readiness", c, nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), "m1_bot") {
		t.Fatal(w.Body.String())
	}
	expect(t, h.do("POST", "/api/ads/campaigns/1/readiness", c, origin, `{}`), 200)
	if got := fa.actions[len(fa.actions)-1]; got != "readiness:1@user:100:true" {
		t.Fatalf("recheck reached the service as %q", got)
	}
	// Another customer names the same id and gets "not found", not the data.
	expect(t, h.do("GET", "/api/ads/campaigns/1/readiness", h.login(200), nil, ""), http.StatusNotFound)
	expect(t, h.do("GET", "/api/ads/campaigns/x/readiness", c, nil, ""), http.StatusBadRequest)
	// The operator routes refuse a customer and speak with no user.
	expect(t, h.do("GET", "/api/admin/ads/campaigns/1/readiness", c, nil, ""), http.StatusForbidden)
	expect(t, h.do("GET", "/api/admin/ads/campaigns/1/readiness", h.login(900), nil, ""), 200)
	if got := fa.actions[len(fa.actions)-1]; got != "readiness:1@:false" {
		t.Fatalf("operator read reached the service as %q", got)
	}
	expect(t, h.do("GET", "/api/admin/ads/member-pool", c, nil, ""), http.StatusForbidden)
	w = h.do("GET", "/api/admin/ads/member-pool", h.login(900), nil, "")
	expect(t, w, 200)
	if !strings.Contains(w.Body.String(), `"healthy":true`) {
		t.Fatal(w.Body.String())
	}
}
