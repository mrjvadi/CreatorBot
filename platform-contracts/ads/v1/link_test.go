package adsv1

import "testing"

func TestAdvertiserLinkMustBeAPrivateInvite(t *testing.T) {
	caller := Caller{ServiceID: "panel", ServiceKey: "k"}
	for _, url := range []string{"https://t.me/+abc", "https://t.me/joinchat/abc", ""} {
		if err := (SetCampaignLink{Caller: caller, ID: 1, JoinURL: url}).Validate(); err != nil {
			t.Fatalf("%q: %v", url, err)
		}
	}
	for _, url := range []string{"https://t.me/publicname", "https://example.com/+abc", "tg://join?invite=abc"} {
		if err := (SetCampaignLink{Caller: caller, ID: 1, JoinURL: url}).Validate(); err == nil {
			t.Fatalf("%q validated", url)
		}
	}
	create := CreateCampaign{Caller: caller, User: "user:1", ChatID: -1, Title: "x",
		JoinURL: "https://t.me/publicname", PricePer100: Money{Asset: "TON", Minor: 1}, Key: "k"}
	if err := create.Validate(); err == nil {
		t.Fatal("a public link validated on create")
	}
	create.JoinURL = "https://t.me/+abc"
	if err := create.Validate(); err != nil {
		t.Fatal(err)
	}
}
