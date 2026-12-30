package memberv1

import (
	"strings"
	"testing"
)

func TestAPoolTokenIsShapeCheckedAndNeverQuoted(t *testing.T) {
	ok := PoolAddRequest{Caller: "panel", Actor: 1, Token: "123456:AAAAAAAAAAAAAAAAAAAAAAAAA"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []PoolAddRequest{
		{Actor: 1, Token: ok.Token}, {Caller: "panel", Token: ok.Token},
		{Caller: "panel", Actor: 1, Token: "123456:short-secret"},
		{Caller: "panel", Actor: 1, Token: ok.Token + " x"},
	} {
		err := bad.Validate()
		if err == nil {
			t.Fatalf("accepted %+v", bad.Actor)
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "AAAA") {
			t.Fatalf("the error quotes the token: %v", err)
		}
	}
}

func TestRemovalRequestsNameOneBot(t *testing.T) {
	if (PoolRemoveRequest{Caller: "panel", Actor: 1}).Validate() == nil {
		t.Fatal("no bot accepted")
	}
	if (PoolRemoveRequest{Caller: "panel", Actor: 1, BotID: 2, CampaignChats: make([]int64, MaxCampaignChats+1)}).Validate() == nil {
		t.Fatal("too many chats accepted")
	}
	if (PoolRisk{}).Any() || !(PoolRisk{Unchecked: 1}).Any() {
		t.Fatal("risk")
	}
}
