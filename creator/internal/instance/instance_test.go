package instance

import (
	"testing"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/subscription"
)

var at = time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)

const maxAge = 2 * time.Minute

func mustNew(t *testing.T) Instance {
	t.Helper()
	i, err := New("inst_1", "sub_1", "prod_up", "ver_1", at)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return i
}

func TestNewWantsToRunButHasNotBeenHeardFrom(t *testing.T) {
	i := mustNew(t)
	if i.Desired != DesiredRunning {
		t.Fatalf("desired = %s", i.Desired)
	}
	if i.Observed != ObservedUnknown {
		t.Fatalf("observed = %s: never having heard from a server must not read as fine", i.Observed)
	}
	if got := i.Health(at, maxAge); got != HealthStale {
		t.Fatalf("health = %s, want stale", got)
	}
}

func TestPlacementHappensOnce(t *testing.T) {
	i := mustNew(t)

	placed, err := i.PlaceOn("srv_a", at)
	if err != nil {
		t.Fatalf("PlaceOn: %v", err)
	}
	if placed.Server != "srv_a" {
		t.Fatalf("server = %s", placed.Server)
	}
	// Re-placing onto the same server is harmless — a retry must not fail.
	if _, err := placed.PlaceOn("srv_a", at); err != nil {
		t.Fatalf("re-placing onto the same server must be idempotent: %v", err)
	}
	// Moving is a different operation with its own data question.
	if _, err := placed.PlaceOn("srv_b", at); err == nil {
		t.Fatal("silently re-placing would answer the data question by losing the data")
	}
	if _, err := i.PlaceOn("", at); err == nil {
		t.Fatal("placing onto no server must fail")
	}
}

func TestHealthComparesDesiredWithObserved(t *testing.T) {
	cases := []struct {
		name     string
		desired  Desired
		observed Observed
		want     Health
	}{
		{"running and up", DesiredRunning, ObservedRunning, HealthConverged},
		{"running and starting", DesiredRunning, ObservedProvisioning, HealthConverging},
		{"running but failed", DesiredRunning, ObservedFailed, HealthDiverged},
		{"running but gone", DesiredRunning, ObservedGone, HealthDiverged},
		{"stopped and down", DesiredStopped, ObservedStopped, HealthConverged},
		{"stopped and gone", DesiredStopped, ObservedGone, HealthConverged},
		{"stopped but running", DesiredStopped, ObservedRunning, HealthDiverged},
		{"removed and gone", DesiredRemoved, ObservedGone, HealthConverged},
		{"removed but running", DesiredRemoved, ObservedRunning, HealthDiverged},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			i := mustNew(t)
			i.Desired = c.desired
			i, err := i.Report(c.observed, "", at)
			if err != nil {
				t.Fatal(err)
			}
			if got := i.Health(at, maxAge); got != c.want {
				t.Fatalf("health = %s, want %s", got, c.want)
			}
		})
	}
}

func TestAnOldReportIsStaleNotDiverged(t *testing.T) {
	i := mustNew(t)
	i, err := i.Report(ObservedRunning, "", at)
	if err != nil {
		t.Fatal(err)
	}

	// The instance may be perfectly fine and the server merely quiet. Calling
	// that "diverged" would turn a reporting outage into a fleet-wide alarm.
	if got := i.Health(at.Add(5*time.Minute), maxAge); got != HealthStale {
		t.Fatalf("health = %s, want stale", got)
	}
	if got := i.Health(at.Add(time.Minute), maxAge); got != HealthConverged {
		t.Fatalf("health = %s, want converged while the report is fresh", got)
	}
}

func TestOutOfOrderReportsAreDropped(t *testing.T) {
	i := mustNew(t)

	i, err := i.Report(ObservedRunning, "", at)
	if err != nil {
		t.Fatal(err)
	}
	// A slow "failed" report from before the instance came up lands late.
	// Applying it would make a healthy instance look broken.
	i, err = i.Report(ObservedFailed, "crashed", at.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if i.Observed != ObservedRunning {
		t.Fatalf("observed = %s: a report older than the last one must be dropped", i.Observed)
	}
	if i.FailureReason != "" {
		t.Fatal("the stale failure reason must not have been applied either")
	}
}

func TestRemovalIsFinal(t *testing.T) {
	i := mustNew(t)

	removed, err := i.Want(DesiredRemoved, at)
	if err != nil {
		t.Fatalf("Want: %v", err)
	}
	if _, err := removed.Want(DesiredRunning, at); err == nil {
		t.Fatal("reviving a removed instance would resurrect data that may already be gone")
	}
	// Asking for removal again is harmless.
	if _, err := removed.Want(DesiredRemoved, at); err != nil {
		t.Fatalf("re-requesting removal must be idempotent: %v", err)
	}
}

func TestUnknownStatesAreRefused(t *testing.T) {
	i := mustNew(t)
	if _, err := i.Want(Desired("sideways"), at); err == nil {
		t.Fatal("an unknown desired state must be refused")
	}
	if _, err := i.Report(Observed("vibing"), "", at); err == nil {
		t.Fatal("an unknown observed state must be refused")
	}
}

func TestNewValidatesItsInputs(t *testing.T) {
	cases := map[string][4]string{
		"no id":           {"", "sub_1", "prod", "ver"},
		"no subscription": {"i", "", "prod", "ver"},
		"no product":      {"i", "sub_1", "", "ver"},
		"no version":      {"i", "sub_1", "prod", ""},
	}
	for name, c := range cases {
		if _, err := New(ID(c[0]), subscription.ID(c[1]), catalog.ProductID(c[2]), catalog.VersionID(c[3]), at); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
	if _, err := New("i", "s", "p", "v", time.Time{}); err == nil {
		t.Error("a zero time must be refused")
	}
}

// ── the subscription is what decides ───────────────────────────────────────

func TestDesiredFollowsTheSubscription(t *testing.T) {
	plan := catalog.Plan{
		ID: "plan_m", Product: "prod_up", Version: "ver_1", Title: "Monthly",
		Price:           moneyv1.MustPositive(moneyv1.AssetTON, 5_000_000_000),
		Term:            catalog.Term{Days: 30},
		Renewable:       true,
		GracePeriodDays: 3,
	}
	start := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	s, err := subscription.Start("sub_1", "user_1", plan, "ver_1", start)
	if err != nil {
		t.Fatal(err)
	}
	day := func(n int) time.Time { return start.Add(time.Duration(n) * 24 * time.Hour) }

	cases := []struct {
		when time.Time
		want Desired
		why  string
	}{
		{day(10), DesiredRunning, "active"},
		{day(31), DesiredRunning, "in grace, so the service keeps working"},
		{day(40), DesiredRemoved, "term and grace both gone"},
	}
	for _, c := range cases {
		if got := DesiredFor(s, c.when); got != c.want {
			t.Errorf("day %s (%s): desired = %s, want %s", c.when.Sub(start), c.why, got, c.want)
		}
	}

	// Cancelling does not stop the instance mid-term.
	cancelled, err := s.Cancel(day(5))
	if err != nil {
		t.Fatal(err)
	}
	if got := DesiredFor(cancelled, day(10)); got != DesiredRunning {
		t.Fatalf("desired = %s: a cancelled subscription keeps running until its term ends", got)
	}
	if got := DesiredFor(cancelled, day(40)); got != DesiredRemoved {
		t.Fatalf("desired = %s once cancelled and lapsed", got)
	}
}
