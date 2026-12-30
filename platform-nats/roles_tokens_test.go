package natsroles_test

import (
	"slices"
	"testing"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
)

// The NATS role names of the services pbotv1.TokenServices names; they are the
// same words.
func TestOnlyTheServicesOfABotMayAskForItsToken(t *testing.T) {
	roles := allRoles(t)
	for _, bot := range pbotv1.TokenBots() {
		var asking []string
		for _, r := range roles {
			if r.Name != "e2e" && slices.Contains(r.Publish, pbotv1.SubjToken(bot)) {
				asking = append(asking, r.Name)
			}
		}
		want := slices.Clone(pbotv1.TokenServices(bot))
		slices.Sort(want)
		slices.Sort(asking)
		if !slices.Equal(asking, want) {
			t.Errorf("the token of %s is asked by %v, want %v", bot, asking, want)
		}
	}
}

// Usernames are public: the services that link to a bot ask them without
// getting any token they could not ask before.
func TestTheServicesThatLinkToABotMayAskItsUsername(t *testing.T) {
	var asking []string
	for _, r := range allRoles(t) {
		if r.Name != "e2e" && slices.Contains(r.Publish, pbotv1.SubjNames) {
			asking = append(asking, r.Name)
		}
	}
	slices.Sort(asking)
	want := []string{"ads", "adsbot", "creator", "creatorbot", "panel", "walletbot"}
	if !slices.Equal(asking, want) {
		t.Errorf("usernames are asked by %v, want %v", asking, want)
	}
}
