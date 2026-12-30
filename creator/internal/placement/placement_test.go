package placement

import (
	"errors"
	"testing"
	"time"

	"github.com/mrjvadi/creator/internal/instance"
)

var now = time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)

const silence = 2 * time.Minute

func healthy(id instance.ServerID, capacity, used int) Server {
	return Server{
		ID: id, Region: "eu", Capacity: capacity, Used: used,
		MemoryFreeMB: 8192, LastSeen: now.Add(-10 * time.Second),
	}
}

func TestLeastLoadedWins(t *testing.T) {
	servers := []Server{
		healthy("srv_a", 10, 8), // 2 free
		healthy("srv_b", 10, 3), // 7 free
		healthy("srv_c", 10, 6), // 4 free
	}
	got, err := Choose(servers, Requirements{}, now, silence)
	if err != nil {
		t.Fatalf("Choose: %v", err)
	}
	if got.ID != "srv_b" {
		t.Fatalf("chose %s, want the emptiest server", got.ID)
	}
}

func TestChoiceIsDeterministic(t *testing.T) {
	servers := []Server{
		healthy("srv_z", 10, 5),
		healthy("srv_a", 10, 5), // same free slots
		healthy("srv_m", 10, 5),
	}
	for range 20 {
		got, err := Choose(servers, Requirements{}, now, silence)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != "srv_a" {
			t.Fatalf("chose %s: a tie must break the same way every time", got.ID)
		}
	}
}

func TestFullDrainingAndSilentServersAreSkipped(t *testing.T) {
	full := healthy("srv_full", 5, 5)

	draining := healthy("srv_drain", 10, 0)
	draining.Draining = true

	silent := healthy("srv_quiet", 10, 0)
	silent.LastSeen = now.Add(-10 * time.Minute)

	never := healthy("srv_new", 10, 0)
	never.LastSeen = time.Time{}

	usable := healthy("srv_ok", 4, 3) // only 1 free, but it is the only one

	got, err := Choose([]Server{full, draining, silent, never, usable}, Requirements{}, now, silence)
	if err != nil {
		t.Fatalf("Choose: %v", err)
	}
	if got.ID != "srv_ok" {
		t.Fatalf("chose %s, want the only usable server", got.ID)
	}
}

func TestRegionIsRespected(t *testing.T) {
	eu := healthy("srv_eu", 10, 9) // nearly full
	ir := Server{ID: "srv_ir", Region: "ir", Capacity: 10, Used: 0,
		MemoryFreeMB: 8192, LastSeen: now}

	got, err := Choose([]Server{eu, ir}, Requirements{Region: "eu"}, now, silence)
	if err != nil {
		t.Fatalf("Choose: %v", err)
	}
	if got.ID != "srv_eu" {
		t.Fatalf("chose %s: a pinned region must win over free capacity elsewhere", got.ID)
	}
}

func TestMemoryFloorIsApplied(t *testing.T) {
	roomy := healthy("srv_big", 10, 9)
	roomy.MemoryFreeMB = 4096

	tight := healthy("srv_small", 10, 0)
	tight.MemoryFreeMB = 256

	got, err := Choose([]Server{tight, roomy}, Requirements{MemoryMB: 1024}, now, silence)
	if err != nil {
		t.Fatalf("Choose: %v", err)
	}
	if got.ID != "srv_big" {
		t.Fatalf("chose %s: a server without the memory must be skipped however empty its slots", got.ID)
	}
}

func TestNoCapacityExplainsWhy(t *testing.T) {
	full := healthy("srv_full", 5, 5)
	draining := healthy("srv_drain", 10, 0)
	draining.Draining = true
	silent := healthy("srv_quiet", 10, 0)
	silent.LastSeen = now.Add(-time.Hour)

	_, err := Choose([]Server{full, draining, silent}, Requirements{}, now, silence)
	if err == nil {
		t.Fatal("a full fleet must fail")
	}

	var noCapacity *ErrNoCapacity
	if !errors.As(err, &noCapacity) {
		t.Fatalf("error = %v, want ErrNoCapacity", err)
	}
	if noCapacity.Considered != 3 {
		t.Fatalf("considered = %d, want 3", noCapacity.Considered)
	}
	// An operator needs to tell "the fleet is full" apart from "the fleet is
	// silent" — they call for completely different responses.
	for _, id := range []instance.ServerID{"srv_full", "srv_drain", "srv_quiet"} {
		if noCapacity.Reasons[id] == "" {
			t.Errorf("no reason recorded for %s", id)
		}
	}
}

func TestEmptyFleetFails(t *testing.T) {
	if _, err := Choose(nil, Requirements{}, now, silence); err == nil {
		t.Fatal("placing onto no servers at all must fail")
	}
}

func TestOverusedServerReportsNoFreeSlots(t *testing.T) {
	// Capacity can be lowered below current usage by an operator; Free must
	// not go negative and read as room.
	s := healthy("srv_over", 5, 8)
	if s.Free() != 0 {
		t.Fatalf("Free() = %d, want 0", s.Free())
	}
	if _, err := Choose([]Server{s}, Requirements{}, now, silence); err == nil {
		t.Fatal("an over-subscribed server must not take more")
	}
}

func TestUtilisationIgnoresUnusableCapacity(t *testing.T) {
	good := healthy("srv_a", 10, 5)

	draining := healthy("srv_b", 100, 0)
	draining.Draining = true

	silent := healthy("srv_c", 100, 0)
	silent.LastSeen = now.Add(-time.Hour)

	used, capacity := Utilisation([]Server{good, draining, silent}, now, silence)
	if used != 5 || capacity != 10 {
		t.Fatalf("utilisation = %d/%d, want 5/10: counting capacity nothing can be placed on would call a full fleet healthy",
			used, capacity)
	}
}

func TestAServerWithoutTheImageIsNotChosen(t *testing.T) {
	without := healthy("srv_a", 10, 0) // emptiest, but has no image
	with := healthy("srv_b", 10, 5)
	with.Images = []string{"registry/echo@sha256:abc"}

	got, err := Choose([]Server{without, with}, Requirements{ArtifactRef: "registry/echo@sha256:abc"}, now, silence)
	if err != nil {
		t.Fatalf("Choose: %v", err)
	}
	if got.ID != "srv_b" {
		t.Fatalf("chose %s, want the only server that holds the image", got.ID)
	}

	_, err = Choose([]Server{without}, Requirements{ArtifactRef: "registry/echo@sha256:abc"}, now, silence)
	var nc *ErrNoCapacity
	if !errors.As(err, &nc) {
		t.Fatalf("want ErrNoCapacity, got %v", err)
	}
	if want := `does not hold image "registry/echo@sha256:abc"`; nc.Reasons["srv_a"] != want {
		t.Fatalf("reason %q, want %q", nc.Reasons["srv_a"], want)
	}
}

func TestAnImageHeldUnderADifferentDigestDoesNotCount(t *testing.T) {
	s := healthy("srv_a", 10, 0)
	s.Images = []string{"registry/echo@sha256:def"}
	if _, err := Choose([]Server{s}, Requirements{ArtifactRef: "registry/echo@sha256:abc"}, now, silence); err == nil {
		t.Fatal("a different build of the same product satisfied the requirement")
	}
}

func TestWithoutAnArtifactRefImagesAreNotChecked(t *testing.T) {
	s := healthy("srv_a", 10, 0) // holds nothing
	got, err := Choose([]Server{s}, Requirements{}, now, silence)
	if err != nil || got.ID != "srv_a" {
		t.Fatalf("no image requirement must keep the old behaviour: %v %v", got.ID, err)
	}
}

func TestRolePoolsPreferDedicatedHosts(t *testing.T) {
	now := time.Now()
	servers := []Server{
		{ID: "general", Role: "general", Capacity: 100, LastSeen: now},
		{ID: "free", Role: "free", Capacity: 2, LastSeen: now},
		{ID: "paid", Role: "paid", Capacity: 2, LastSeen: now},
		{ID: "backup", Role: "backup", Capacity: 1000, LastSeen: now},
	}
	for _, req := range []Requirements{{Free: true}, {Free: false}} {
		want := "paid"
		if req.Free {
			want = "free"
		}
		server, err := Choose(servers, req, now, time.Minute)
		if err != nil || string(server.ID) != want {
			t.Fatalf("want %s, got %+v (%v)", want, server, err)
		}
	}
	servers[1].Used = 2
	server, err := Choose(servers, Requirements{Free: true}, now, time.Minute)
	if err != nil || server.ID != "general" {
		t.Fatalf("expected general fallback, got %+v (%v)", server, err)
	}
}

func tagged(id instance.ServerID, used int, refuse bool, tags ...string) Server {
	s := healthy(id, 2, used)
	s.Tags, s.RefuseUntagged = tags, refuse
	return s
}

func TestTagsDecideWhereAPlanInstalls(t *testing.T) {
	servers := []Server{tagged("free1", 0, true, "free"), tagged("pro1", 0, true, "pro"), tagged("plain", 0, false)}
	got, err := Choose(servers, Requirements{Tags: []string{"pro"}}, now, silence)
	if err != nil || got.ID != "pro1" {
		t.Fatalf("a pro plan must land on the pro server, got %v %v", got.ID, err)
	}
	got, err = Choose(servers, Requirements{Tags: []string{"film", "free"}}, now, silence)
	if err != nil || got.ID != "free1" {
		t.Fatalf("one shared tag is enough, got %v %v", got.ID, err)
	}
	// An untagged plan only goes where the switch is on.
	got, err = Choose(servers, Requirements{}, now, silence)
	if err != nil || got.ID != "plain" {
		t.Fatalf("an untagged plan must land on the server that accepts untagged plans, got %v %v", got.ID, err)
	}
	if _, err = Choose(servers[:2], Requirements{}, now, silence); err == nil {
		t.Fatal("untagged plan placed on servers that refuse untagged plans")
	}
	if _, err = Choose(servers, Requirements{Tags: []string{"nobody"}}, now, silence); err == nil {
		t.Fatal("a tag no server has must fail")
	}
}

func TestFreeSlotsAndTagSlots(t *testing.T) {
	servers := []Server{tagged("a", 2, true, "free"), tagged("b", 1, true, "free", "pro")}
	free, total, fits := FreeSlots(servers, Requirements{Tags: []string{"free"}}, now, silence)
	if free != 1 || total != 4 || fits != 2 {
		t.Fatalf("free/total/fits = %d/%d/%d, want 1/4/2 (a full server stays in the pool)", free, total, fits)
	}
	ts := TagSlots(servers, now, silence)
	if ts["free"] != [2]int{1, 4} || ts["pro"] != [2]int{1, 2} {
		t.Fatalf("tag slots %v", ts)
	}
	if free, _, fits = FreeSlots(servers, Requirements{Tags: []string{"none"}}, now, silence); free != 0 || fits != 0 {
		t.Fatal("no server has that tag")
	}
}
