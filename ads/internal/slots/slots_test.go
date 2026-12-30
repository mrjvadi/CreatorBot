package slots

import (
	"testing"

	sponsorv1 "github.com/mrjvadi/platform-contracts/sponsor/v1"
)

var pool = []Campaign{
	{ChatID: -1, Title: "Main", JoinURL: "https://t.me/+m", Main: true, Active: true},
	{ChatID: -2, Title: "A", JoinURL: "https://t.me/+a", Active: true},
	{ChatID: -3, Title: "B", JoinURL: "https://t.me/+b", Active: true},
	{ChatID: -4, Title: "Off", JoinURL: "https://t.me/+o", Active: false},
}

func TestFreeBotGetsMainFirstThenOthers(t *testing.T) {
	got := Assign("inst_1", 2, 1, pool)
	if len(got) != 3 || got[0].ChatID != -1 || !got[0].Slot.Main || got[0].Kind != "owned" || got[0].Index != 0 {
		t.Fatalf("%+v", got)
	}
	if got[1].Kind != "owned" || got[1].Slot.Main || got[1].Slot.Sold {
		t.Fatalf("second owned seat: %+v", got[1])
	}
	if got[2].Kind != "granted" || !got[2].Slot.Sold || got[2].Index != 2 || got[2].ChatID == got[1].ChatID {
		t.Fatalf("granted seat: %+v", got[2])
	}
	for _, s := range got {
		if s.ChatID == -4 {
			t.Fatal("an inactive campaign was placed")
		}
	}
}

func TestPaidBotHasNoOwnedSeatAndFillsOnlyWhatWasGranted(t *testing.T) {
	if got := Assign("inst_1", 0, 0, pool); len(got) != 0 {
		t.Fatalf("nothing granted: %+v", got)
	}
	got := Assign("inst_1", 0, 2, pool)
	if len(got) != 2 || got[0].Kind != "granted" || got[0].Index != 0 || !got[0].Slot.Sold || got[1].Index != 1 {
		t.Fatalf("%+v", got)
	}
	// More seats than campaigns: the rest stay empty (reserved on the bot).
	if got := Assign("inst_1", 0, 5, pool); len(got) != 3 {
		t.Fatalf("overfilled: %+v", got)
	}
	// On a paid bot the main sponsor is a sponsor like any other.
	if got := Assign("inst_1", 0, 1, pool[:1]); len(got) != 1 || got[0].ChatID != -1 || !got[0].Slot.Sold || got[0].Slot.Main {
		t.Fatalf("main on a paid bot: %+v", got)
	}
	if got := Assign("inst_1", 0, 3, pool); len(got) != 3 {
		t.Fatalf("paid bot with three seats and three active campaigns: %+v", got)
	}
}

func TestAssignmentIsDeterministicAndSpread(t *testing.T) {
	a, b := Assign("inst_x", 0, 1, pool), Assign("inst_x", 0, 1, pool)
	if a[0].ChatID != b[0].ChatID {
		t.Fatal("not deterministic")
	}
	seen := map[int64]bool{}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		seen[Assign(name, 0, 1, pool)[0].ChatID] = true
	}
	if len(seen) < 2 {
		t.Fatal("every bot got the same sponsor")
	}
}

func TestEverySlotServedPassesIfUnverifiable(t *testing.T) {
	pool := []Campaign{
		{ChatID: -1, Title: "main", JoinURL: "https://t.me/+m", Main: true, Active: true},
		{ChatID: -2, Title: "b", JoinURL: "https://t.me/+b", Active: true},
		{ChatID: -3, Title: "c", JoinURL: "https://t.me/+c", Active: true},
	}
	seats := Assign("inst_1", 2, 1, pool)
	if len(seats) == 0 {
		t.Fatal("no seats")
	}
	for _, s := range seats {
		if !s.Slot.PassIfUnverifiable {
			t.Fatalf("seat %d (%s) must carry the pass flag: %+v", s.Index, s.Kind, s.Slot)
		}
	}
}

func TestViewSlotsAreRotatedByBotCappedAndStable(t *testing.T) {
	var vpool []sponsorv1.Slot
	for i := int64(1); i <= 5; i++ {
		vpool = append(vpool, sponsorv1.Slot{Kind: sponsorv1.KindView, CampaignID: i})
	}
	a := DealViews("bot_a", vpool)
	if len(a) != MaxViewSlots {
		t.Fatalf("offered %d", len(a))
	}
	again := DealViews("bot_a", vpool)
	for i := range a {
		if a[i].CampaignID != again[i].CampaignID {
			t.Fatal("not stable")
		}
	}
	starts := map[int64]bool{}
	for _, name := range []string{"bot_a", "bot_b", "bot_c", "bot_d", "bot_e", "bot_f"} {
		starts[DealViews(name, vpool)[0].CampaignID] = true
	}
	if len(starts) < 2 {
		t.Fatal("every bot starts with the same ad")
	}
	if DealViews("x", nil) != nil || len(DealViews("x", vpool[:1])) != 1 {
		t.Fatal("small pools")
	}
}
