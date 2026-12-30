package natsroles_test

import (
	"slices"
	"testing"

	memberv1 "github.com/mrjvadi/platform-contracts/member/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
)

func TestEachPlatformBotReachesOnlyItsOwnSwitches(t *testing.T) {
	for _, bot := range pbotv1.Bots() {
		pub := subjectsOf(byName(t, pbotv1.Service(bot)))
		for _, other := range pbotv1.Bots() {
			mine := other == bot
			if pub[pbotv1.SubjConfig(other)] != mine || pub[pbotv1.SubjSeen(other)] != mine || pub[pbotv1.SubjGate(other)] != mine ||
				pub[pbotv1.SubjBroadcastClaim(other)] != mine || pub[pbotv1.SubjBroadcastSettle(other)] != mine {
				t.Errorf("%s bot on %s's subjects", bot, other)
			}
		}
	}
	want := []string{memberv1.SubjCheck, memberv1.SubjStanding, memberv1.SubjSuggest, memberv1.SubjAdminPool}
	if p := byName(t, "platformbots").Publish; !slices.Equal(p, want) {
		t.Errorf("platformbots publishes %v", p)
	}
}
