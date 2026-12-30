package versionpolicy

import (
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

var t0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func v(id string, days int) Version {
	return Version{ID: id, Name: id, CreatedAt: t0.AddDate(0, 0, days)}
}

func ok(cur, target Version) Facts {
	return Facts{Current: cur, Target: target, Running: true, MaxChanges: 5, Prepared: true}
}

func TestOrderIsCreationOrderThenID(t *testing.T) {
	a, b := v("a", 1), v("b", 2)
	if !Before(a, b) || Before(b, a) || Before(a, a) {
		t.Fatal("order by created_at is wrong")
	}
	// Equal times fall back to the id, so the order is total.
	x, y := Version{ID: "x", CreatedAt: t0}, Version{ID: "y", CreatedAt: t0}
	if !Before(x, y) || Before(y, x) {
		t.Fatal("tie is not broken by id")
	}
	// With release_key known it decides, not the build time: 0.3.2 built after
	// 0.4.0 is the older one.
	newer := Version{ID: "1", CreatedAt: t0, Key: []int64{0, 4, 0, 1, 1}}
	fix := Version{ID: "2", CreatedAt: t0.Add(time.Hour), Key: []int64{0, 3, 2, 1, 2}}
	if !Before(fix, newer) || Before(newer, fix) || !Downgrade(newer, fix) {
		t.Fatal("the build time decided the order")
	}
}

func TestInstallable(t *testing.T) {
	old, mid, cur, newer := v("old", 1), v("mid", 2), v("cur", 3), v("new", 4)
	cases := []struct {
		name string
		mut  func(*Facts)
		from Version
		to   Version
		want string
	}{
		{"upgrade", func(*Facts) {}, cur, newer, ""},
		{"downgrade", func(*Facts) {}, cur, mid, ""},
		{"same version", func(*Facts) {}, cur, cur, creatorv1.ReasonSameVersion},
		{"not running", func(f *Facts) { f.Running = false }, cur, newer, creatorv1.ReasonInstanceNotRunning},
		{"change in progress", func(f *Facts) { f.InFlight = true }, cur, newer, creatorv1.ReasonChangeInProgress},
		{"fifth change is fine", func(f *Facts) { f.ChangesLastDay = 4 }, cur, newer, ""},
		{"sixth change is not", func(f *Facts) { f.ChangesLastDay = 5 }, cur, newer, creatorv1.ReasonDailyLimit},
		{"no limit configured", func(f *Facts) { f.MaxChanges = 0; f.ChangesLastDay = 99 }, cur, newer, ""},
		{"security floor blocks a downgrade", func(f *Facts) { f.SecurityFloor = cur }, cur, mid, creatorv1.ReasonBelowSecurityFloor},
		{"the security floor itself is installable", func(f *Facts) { f.SecurityFloor = mid }, cur, mid, ""},
		{"schema floor blocks a downgrade", func(f *Facts) { f.SchemaBlocked = true }, cur, old, creatorv1.ReasonBelowSchemaFloor},
		{"not prepared", func(f *Facts) { f.Prepared = false }, cur, newer, creatorv1.ReasonNotPreparedOnServer},
		// Precedence: the "not now" reasons win over the release's own.
		{"same wins over all", func(f *Facts) { f.Running = false; f.InFlight = true }, cur, cur, creatorv1.ReasonSameVersion},
		{"not running wins over in-flight", func(f *Facts) { f.Running = false; f.InFlight = true }, cur, newer, creatorv1.ReasonInstanceNotRunning},
		{"in-flight wins over the limit", func(f *Facts) { f.InFlight = true; f.ChangesLastDay = 9 }, cur, newer, creatorv1.ReasonChangeInProgress},
		{"limit wins over the floors", func(f *Facts) { f.ChangesLastDay = 9; f.SecurityFloor = cur }, cur, mid, creatorv1.ReasonDailyLimit},
		{"security floor wins over schema floor", func(f *Facts) { f.SecurityFloor = cur; f.SchemaBlocked = true }, cur, old, creatorv1.ReasonBelowSecurityFloor},
		{"schema floor wins over unprepared", func(f *Facts) { f.SchemaBlocked = true; f.Prepared = false }, cur, old, creatorv1.ReasonBelowSchemaFloor},
	}
	for _, c := range cases {
		f := ok(c.from, c.to)
		c.mut(&f)
		if got := Installable(f); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDowngradeAndKey(t *testing.T) {
	if !Downgrade(v("b", 2), v("a", 1)) || Downgrade(v("a", 1), v("b", 2)) {
		t.Fatal("downgrade direction")
	}
	if ChangeKey("user:1", "i", "k") != ChangeKey("user:1", "i", "k") || ChangeKey("user:1", "i", "k") == ChangeKey("user:2", "i", "k") {
		t.Fatal("key must be stable per user/instance/key and differ between users")
	}
}
