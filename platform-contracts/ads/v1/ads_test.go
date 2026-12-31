package adsv1

import (
	"testing"

	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
)

func TestValidators(t *testing.T) {
	if err := (Category{ID: "cinema", Title: "Cinema", RateBps: 10000}).Validate(); err != nil {
		t.Error(err)
	}
	for name, c := range map[string]Category{
		"upper": {ID: "Cinema", Title: "x", RateBps: 1},
		"space": {ID: "a b", Title: "x", RateBps: 1},
		"rate":  {ID: "a", Title: "x", RateBps: 20001},
		"title": {ID: "a", RateBps: 1},
	} {
		if c.Validate() == nil {
			t.Errorf("category %s accepted", name)
		}
	}
	good := Settings{FeeBps: 1500, Asset: "CREDIT", Tiers: []Tier{{60, 1000}, {3600, 2500}, {86400, 5000}, {7 * 86400, 10000}}}
	if err := good.Validate(); err != nil {
		t.Error(err)
	}
	bad := good
	bad.Tiers = []Tier{{60, 1000}, {60, 2000}}
	if bad.Validate() == nil {
		t.Error("non-increasing tiers accepted")
	}
	bad = good
	bad.Tiers = []Tier{{60, 1000}, {3600, 500}}
	if bad.Validate() == nil {
		t.Error("decreasing share accepted")
	}
	// An old console still sends a link; it is ignored, not validated.
	if err := (Campaign{ChatID: -1, Title: "x", JoinURL: "https://evil", PricePer100: Money{"CREDIT", 1}}).Validate(); err != nil {
		t.Error(err)
	}
	if (SetCategory{Caller: Caller{ServiceID: "hub"}, Instance: "i"}).Validate() == nil {
		t.Error("empty category accepted")
	}
	ok := Caller{ServiceID: "hub"}
	if err := (CreateCampaign{Caller: ok, User: "user:1", ChatID: -1, Title: "x", JoinURL: "https://t.me/+x", PricePer100: Money{"CREDIT", 5}, Key: "k"}).Validate(); err != nil {
		t.Error(err)
	}
	if (CreateCampaign{Caller: ok, User: "user:1", ChatID: -1, Title: "x", JoinURL: "https://t.me/+x", PricePer100: Money{"CREDIT", 0}, Key: "k"}).Validate() == nil {
		t.Error("free campaign accepted")
	}
	if (FundCampaign{Caller: ok, User: "user:1", ID: 1, Amount: Money{"CREDIT", -1}, Key: "k"}).Validate() == nil {
		t.Error("negative funding accepted")
	}
}

func TestAViewCampaignNeedsACreativeAndNoChat(t *testing.T) {
	ok := Caller{ServiceID: "hub"}
	good := CreateCampaign{Caller: ok, User: "user:1", Title: "t", Kind: KindView, PricePer100: Money{"TON", 5}, Key: "k",
		Creative: &Creative{Text: "hello", Buttons: [][]sponsorv1.Button{{{Text: "Go", URL: "https://t.me/x"}}}}}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := good
	bad.Creative = nil
	if bad.Validate() == nil {
		t.Error("view campaign without creative accepted")
	}
	bad = good
	bad.Creative = &Creative{Text: "x", Buttons: [][]sponsorv1.Button{{{Text: "Go", URL: "ftp://x"}}}}
	if bad.Validate() == nil {
		t.Error("unsafe button accepted")
	}
	bad = good
	bad.Photo = make([]byte, MaxCreativeBytes+1)
	if bad.Validate() == nil {
		t.Error("oversize photo accepted")
	}
}
