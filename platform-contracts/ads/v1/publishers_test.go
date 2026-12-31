package adsv1

import (
	"strings"
	"testing"
	"time"

	linkv1 "github.com/mrjvadi/platform-contracts/link/v1"
)

var caller = Caller{ServiceID: "panel", ServiceKey: "k"}
var t0 = time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func TestCampaignPublishing(t *testing.T) {
	base := Campaign{ChatID: -1, Title: "x", JoinURL: "https://t.me/+x", PricePer100: Money{"TON", 1}}
	for _, h := range []int{0, 1, 24, MaxPostHours} {
		c := base
		c.Publishers, c.PostHours = true, h
		if err := c.Validate(); err != nil {
			t.Errorf("hours %d: %v", h, err)
		}
	}
	for _, h := range []int{-1, MaxPostHours + 1} {
		c := base
		c.PostHours = h
		if c.Validate() == nil {
			t.Errorf("hours %d accepted", h)
		}
	}
	view := Campaign{Kind: KindView, Title: "v", PricePer100: Money{"TON", 1}, Creative: &Creative{Text: "hi"}, Publishers: true}
	if view.Validate() == nil {
		t.Error("view campaign for publishers accepted")
	}
	cc := CreateCampaign{Caller: caller, User: "user:1", ChatID: -1, Title: "x", JoinURL: "https://t.me/+x",
		PricePer100: Money{"TON", 1}, Key: "k", Publishers: true, PostHours: 500}
	if cc.Validate() == nil {
		t.Error("create with 500 hours accepted")
	}
	cc.PostHours = 48
	if err := cc.Validate(); err != nil {
		t.Error(err)
	}
	if DefaultPostHours != 24 {
		t.Error("default")
	}
}

func TestSettingsPublisherFields(t *testing.T) {
	good := Settings{FeeBps: 1, Asset: "TON", Tiers: []Tier{{60, 1000}}, PublisherDailyCap: 3, GroupMinScore: 50}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*Settings){
		"cap": func(s *Settings) { s.PublisherDailyCap = 51 }, "negcap": func(s *Settings) { s.PublisherDailyCap = -1 },
		"score": func(s *Settings) { s.GroupMinScore = 101 }, "negscore": func(s *Settings) { s.GroupMinScore = -1 },
	} {
		s := good
		mut(&s)
		if s.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestPublisherListAndChat(t *testing.T) {
	if (PublisherListRequest{Caller: caller, Kind: "channel", State: "review", Limit: 50}).Validate() != nil {
		t.Error("good list refused")
	}
	for name, r := range map[string]PublisherListRequest{
		"caller": {}, "kind": {Caller: caller, Kind: "x"}, "state": {Caller: caller, State: "x"},
		"limit": {Caller: caller, Limit: MaxPage + 1}, "neg": {Caller: caller, Limit: -1},
	} {
		if r.Validate() == nil {
			t.Errorf("list %s accepted", name)
		}
	}
	if (PublisherChatRequest{Caller: caller}).Validate() == nil || (PublisherChatRequest{ChatID: 1}).Validate() == nil {
		t.Error("chat request accepted")
	}
	if (PublisherChatRequest{Caller: caller, ChatID: 1}).Validate() != nil {
		t.Error("good chat request refused")
	}
}

func TestPublisherDecideAndUpdate(t *testing.T) {
	ok := PublisherDecide{Caller: caller, ChatID: 1, Approve: true, Rate: &Money{"TON", 5}, By: "admin"}
	if ok.Validate() != nil {
		t.Fatal("good decision refused")
	}
	if (PublisherDecide{Caller: caller, ChatID: 1, By: "admin"}).Validate() != nil {
		t.Error("rejection needs no rate")
	}
	for name, r := range map[string]PublisherDecide{
		"norate":  {Caller: caller, ChatID: 1, Approve: true, By: "a"},
		"zero":    {Caller: caller, ChatID: 1, Approve: true, Rate: &Money{"TON", 0}, By: "a"},
		"noasset": {Caller: caller, ChatID: 1, Approve: true, Rate: &Money{"", 1}, By: "a"},
		"chat":    {Caller: caller, Approve: false, By: "a"}, "by": {Caller: caller, ChatID: 1},
	} {
		if r.Validate() == nil {
			t.Errorf("decide %s accepted", name)
		}
	}
	u := PublisherUpdate{Caller: caller, ChatID: 1, By: "a", Rate: &Money{"TON", 0}, Tier: ptr("gold"), Enabled: ptr(false), DailyCap: ptr(2)}
	if u.Validate() != nil {
		t.Fatal("good update refused")
	}
	for name, r := range map[string]PublisherUpdate{
		"chat": {Caller: caller, By: "a"}, "by": {Caller: caller, ChatID: 1},
		"rate": {Caller: caller, ChatID: 1, By: "a", Rate: &Money{"TON", -1}},
		"tier": {Caller: caller, ChatID: 1, By: "a", Tier: ptr("Gold X")},
		"cap":  {Caller: caller, ChatID: 1, By: "a", DailyCap: ptr(99)},
	} {
		if r.Validate() == nil {
			t.Errorf("update %s accepted", name)
		}
	}
}

func TestGroupTierTable(t *testing.T) {
	good := GroupTierTable{Tiers: []GroupTier{
		{Key: "basic", MinScore: 0, Rate: Money{"TON", 10}},
		{Key: "good", MinScore: 50, Rate: Money{"TON", 20}},
		{Key: "top", MinScore: 80, Rate: Money{"TON", 20}},
	}}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	if (SaveGroupTiers{Caller: caller, Table: good}).Validate() != nil || (SaveGroupTiers{Table: good}).Validate() == nil {
		t.Error("save validation")
	}
	cp := func(mut func(*GroupTierTable)) GroupTierTable {
		g := GroupTierTable{Tiers: append([]GroupTier(nil), good.Tiers...)}
		mut(&g)
		return g
	}
	for name, g := range map[string]GroupTierTable{
		"empty":    {},
		"dupkey":   cp(func(g *GroupTierTable) { g.Tiers[1].Key = "basic" }),
		"badkey":   cp(func(g *GroupTierTable) { g.Tiers[1].Key = "Good" }),
		"score":    cp(func(g *GroupTierTable) { g.Tiers[1].MinScore = 0 }),
		"over":     cp(func(g *GroupTierTable) { g.Tiers[2].MinScore = 101 }),
		"asset":    cp(func(g *GroupTierTable) { g.Tiers[1].Rate.Asset = "USD" }),
		"noasset":  cp(func(g *GroupTierTable) { g.Tiers[0].Rate.Asset = "" }),
		"falling":  cp(func(g *GroupTierTable) { g.Tiers[2].Rate.Minor = 5 }),
		"negative": cp(func(g *GroupTierTable) { g.Tiers[0].Rate.Minor = -1 }),
	} {
		if g.Validate() == nil {
			t.Errorf("tiers %s accepted", name)
		}
	}
}

func TestBans(t *testing.T) {
	if (BanRequest{Caller: caller, Target: BanUser, ID: 5, By: "a"}).Validate() != nil {
		t.Fatal("good ban refused")
	}
	for name, r := range map[string]BanRequest{
		"caller": {Target: BanUser, ID: 5, By: "a"}, "target": {Caller: caller, Target: "x", ID: 5, By: "a"},
		"id": {Caller: caller, Target: BanChat, By: "a"}, "by": {Caller: caller, Target: BanChat, ID: 1},
	} {
		if r.Validate() == nil {
			t.Errorf("ban %s accepted", name)
		}
	}
	if (BansRequest{Caller: caller, Target: BanChat, Active: true, Limit: 10}).Validate() != nil {
		t.Error("good bans list refused")
	}
	if (BansRequest{Caller: caller, Target: "x"}).Validate() == nil || (BansRequest{Caller: caller, Limit: 999}).Validate() == nil || (BansRequest{}).Validate() == nil {
		t.Error("bad bans list accepted")
	}
}

func TestVerification(t *testing.T) {
	for _, s := range []string{"inst-ab12", "chan:-1001", "grp:-5"} {
		if !ValidSource(s) {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{"", "inst-", "chan:", "bot:1", "grp:1 2", "x"} {
		if ValidSource(s) {
			t.Errorf("%q accepted", s)
		}
	}
	if (VerifySourceRequest{Caller: caller, Source: "chan:-1", Days: 30, Recent: 20}).Validate() != nil {
		t.Error("good source request refused")
	}
	for name, r := range map[string]VerifySourceRequest{
		"caller": {Source: "chan:-1"}, "source": {Caller: caller, Source: "x"},
		"days": {Caller: caller, Source: "chan:-1", Days: 400}, "recent": {Caller: caller, Source: "chan:-1", Recent: 1000},
	} {
		if r.Validate() == nil {
			t.Errorf("source %s accepted", name)
		}
	}
	if (VerifyUserRequest{Caller: caller, User: 5, Recent: 10}).Validate() != nil {
		t.Error("good user request refused")
	}
	if (VerifyUserRequest{Caller: caller}).Validate() == nil || (VerifyUserRequest{User: 1}).Validate() == nil || (VerifyUserRequest{Caller: caller, User: 1, Recent: -1}).Validate() == nil {
		t.Error("bad user request accepted")
	}
}

func TestAuditRequest(t *testing.T) {
	good := AuditRequest{Caller: caller, By: AuditByUser, ID: 5, Kinds: []string{AuditJoin, AuditPayout}, From: t0, To: t0.Add(time.Hour), Limit: 50}
	if good.Validate() != nil {
		t.Fatal("good audit refused")
	}
	for name, mut := range map[string]func(*AuditRequest){
		"caller": func(r *AuditRequest) { r.Caller = Caller{} }, "by": func(r *AuditRequest) { r.By = "x" },
		"id": func(r *AuditRequest) { r.ID = 0 }, "range": func(r *AuditRequest) { r.To = t0.Add(-time.Hour) },
		"kinds": func(r *AuditRequest) { r.Kinds = make([]string, 21) }, "limit": func(r *AuditRequest) { r.Limit = MaxPage + 1 },
	} {
		r := good
		mut(&r)
		if r.Validate() == nil {
			t.Errorf("audit %s accepted", name)
		}
	}
}

func TestOwnerRequests(t *testing.T) {
	if (MyChatsRequest{Caller: caller, User: "user:7"}).Validate() != nil {
		t.Fatal("good refused")
	}
	if (MyChatsRequest{Caller: caller, User: "7"}).Validate() == nil || (MyChatsRequest{User: "user:7"}).Validate() == nil {
		t.Error("bad owner request accepted")
	}
	good := MyChatUpdate{Caller: caller, User: "user:7", ChatID: -5, Approval: ptr("auto"), DailyCap: ptr(2),
		Windows: &[]linkv1.Window{{Days: 3, From: 60, To: 120}}}
	if good.Validate() != nil {
		t.Fatal("good update refused")
	}
	empty := MyChatUpdate{Caller: caller, User: "user:7", ChatID: -5, Windows: &[]linkv1.Window{}}
	if empty.Validate() != nil {
		t.Error("clearing windows refused")
	}
	for name, mut := range map[string]func(*MyChatUpdate){
		"user": func(r *MyChatUpdate) { r.User = "x" }, "chat": func(r *MyChatUpdate) { r.ChatID = 0 },
		"approval": func(r *MyChatUpdate) { r.Approval = ptr("sometimes") }, "cap": func(r *MyChatUpdate) { r.DailyCap = ptr(-1) },
		"window": func(r *MyChatUpdate) { r.Windows = &[]linkv1.Window{{Days: 0}} },
	} {
		r := good
		mut(&r)
		if r.Validate() == nil {
			t.Errorf("my update %s accepted", name)
		}
	}
}

func TestPublisherSubjects(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range append(OperatorSubjects(), OwnerSubjects()...) {
		if !strings.HasPrefix(s, Service+".") {
			t.Errorf("%s outside %s", s, Service)
		}
		if seen[s] {
			t.Errorf("%s twice", s)
		}
		seen[s] = true
		if strings.Contains(s, ".admin.") {
			t.Errorf("%s", s)
		}
	}
	if len(OperatorSubjects()) != 12 || len(OwnerSubjects()) != 3 {
		t.Error("subject count changed: update the roles")
	}
}
