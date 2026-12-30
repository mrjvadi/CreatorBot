package bottoken

import (
	"context"
	"errors"
	"testing"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
)

func TestNamesFollowTheSwitchAndFallBackToTheEnvironment(t *testing.T) {
	answer, failing := map[string]string{}, false
	n := &Names{fetch: func(context.Context) (pbotv1.NamesReply, error) {
		if failing {
			return pbotv1.NamesReply{}, errors.New("no responders")
		}
		return pbotv1.NamesReply{Names: answer}, nil
	}}
	wallet, off := n.Of(pbotv1.Wallet, "env_wallet"), n.Of(pbotv1.Ads, "")
	n.refresh(context.Background())
	if wallet() != "env_wallet" {
		t.Fatal(wallet())
	}
	answer = map[string]string{pbotv1.Wallet: "new_wallet", pbotv1.Ads: "new_ads"}
	n.refresh(context.Background())
	failing = true
	n.refresh(context.Background()) // nobody answers: the last known stays
	if wallet() != "new_wallet" || off() != "" {
		t.Fatal(wallet(), off())
	}
	var none *Names
	if none.Of(pbotv1.Wallet, "env_wallet")() != "env_wallet" {
		t.Fatal("without a follower")
	}
}
