package service_test

import (
	"context"
	"testing"
	"time"

	adsv1 "github.com/mrjvadi/platform-contracts/ads/v1"
	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"

	"github.com/mrjvadi/ads/internal/store"
)

func (r *rig) settings(t *testing.T) adsv1.Settings {
	t.Helper()
	s, err := r.svc.Settings(context.Background(), adsv1.AdminRequest{Caller: r.hub})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (r *rig) buttons(t *testing.T, mode string) adsv1.Settings {
	t.Helper()
	s := r.settings(t)
	s.PlatformButtons = mode
	out, err := r.svc.SaveSettings(context.Background(), adsv1.SaveSettings{Caller: r.hub, Settings: s, By: "user:1"})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func owned(t *testing.T, r *rig, instance string) int {
	t.Helper()
	return r.slots(t, instance, 0).PlatformSlots
}

func TestThePlatformButtonsModeDecidesEachBotsOwnSeats(t *testing.T) {
	r := setup(t)
	r.creator.bots["inst_zero"] = creatorv1.Instance{ID: "inst_zero", User: "user:9", Free: true, PlatformSlots: 0}
	r.creator.bots["inst_blocked"] = creatorv1.Instance{ID: "inst_blocked", User: "user:9", Free: true, PlatformSlots: 2}
	r.slots(t, "inst_blocked", 0)
	if err := r.store.SetBotQuality(context.Background(), "inst_blocked", 0.5, true); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		mode                        string
		free, zero, paid, forbidden int
	}{
		{adsv1.PlatformFree, 1, 0, 0, 0},
		{adsv1.PlatformAll, 1, 0, 1, 0},
		{adsv1.PlatformOff, 0, 0, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.mode, func(t *testing.T) {
			r.buttons(t, c.mode)
			for bot, want := range map[string]int{"inst_free": c.free, "inst_zero": c.zero, "inst_paid": c.paid, "inst_blocked": c.forbidden} {
				s := r.slots(t, bot, 0)
				if s.PlatformSlots != want || len(s.Slots) != want {
					t.Errorf("%s: %d owned, %d rows, want %d", bot, s.PlatformSlots, len(s.Slots), want)
				}
			}
		})
	}
}

func TestTheModeLeavesSoldSeatsAndViewAdsAlone(t *testing.T) {
	r := setup(t)
	r.viewCampaign(t, "user:50", "v1", 100_000, 1_000_000, nil)
	for _, mode := range []string{adsv1.PlatformFree, adsv1.PlatformAll, adsv1.PlatformOff} {
		r.buttons(t, mode)
		sold, views := 0, 0
		for _, s := range r.slots(t, "inst_free", 2).Slots {
			switch {
			case s.Sold:
				sold++
			case s.Kind != "":
				views++
			}
		}
		// Two sponsors: where one sits in the owned seat, one is left to sell.
		want := 2
		if mode != adsv1.PlatformOff {
			want = 1
		}
		if sold != want || views != 1 {
			t.Errorf("%s: %d sold, %d views; want %d, 1", mode, sold, views, want)
		}
	}
}

// An older panel does not know the field: its save keeps the stored mode.
func TestASaveWithoutTheModeKeepsIt(t *testing.T) {
	r := setup(t)
	r.buttons(t, adsv1.PlatformOff)
	old := r.settings(t)
	old.PlatformButtons = ""
	old.FeeBps = 2000
	got, err := r.svc.SaveSettings(context.Background(), adsv1.SaveSettings{Caller: r.hub, Settings: old})
	if err != nil {
		t.Fatal(err)
	}
	if got.PlatformButtons != adsv1.PlatformOff || got.FeeBps != 2000 {
		t.Fatalf("%+v", got)
	}
}

func TestOnlyAnOperatorChangesTheModeAndTheChangeIsAudited(t *testing.T) {
	r := setup(t)
	ctx := context.Background()
	s := r.settings(t)
	s.PlatformButtons = adsv1.PlatformOff
	if _, err := r.svc.SaveSettings(ctx, adsv1.SaveSettings{Caller: r.product, Settings: s}); err == nil {
		t.Fatal("a non-operator changed the mode")
	}
	s.PlatformButtons = "sometimes"
	if _, err := r.svc.SaveSettings(ctx, adsv1.SaveSettings{Caller: r.hub, Settings: s}); err == nil {
		t.Fatal("an unknown mode was accepted")
	}
	r.now = r.now.Add(time.Minute)
	before := len(r.audits(t, 4242))
	s.PlatformButtons = adsv1.PlatformAll
	if _, err := r.svc.SaveSettings(ctx, adsv1.SaveSettings{Caller: r.hub, Settings: s, By: "user:4242"}); err != nil {
		t.Fatal(err)
	}
	// Saving the same mode again is not a change.
	if _, err := r.svc.SaveSettings(ctx, adsv1.SaveSettings{Caller: r.hub, Settings: s, By: "user:4242"}); err != nil {
		t.Fatal(err)
	}
	rows := r.audits(t, 4242)
	if len(rows) != before+1 || rows[0].Kind != adsv1.AuditPlatformButtons || rows[0].Actor != "panel" {
		t.Fatalf("audit: %+v", rows)
	}
}

func (r *rig) audits(t *testing.T, operator int64) []store.AuditRow {
	t.Helper()
	rows, err := r.store.Audit(context.Background(), store.AuditFilter{By: "user", ID: operator, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestSettingsCountTheBotsReachedAndTheBotViewSaysWhatItCarries(t *testing.T) {
	r := setup(t)
	r.slots(t, "inst_free", 0)
	r.slots(t, "inst_paid", 0)
	got := r.buttons(t, adsv1.PlatformAll)
	if got.FreeBots != 1 || got.PaidBots != 1 {
		t.Fatalf("counts: %+v", got)
	}
	in, err := r.svc.Instance(context.Background(), adsv1.InstanceRequest{Caller: r.hub, Instance: "inst_paid", User: "user:7"})
	if err != nil {
		t.Fatal(err)
	}
	if in.PlatformButtons != adsv1.PlatformAll || in.PlatformSlots != 1 {
		t.Fatalf("instance: %+v", in)
	}
}
