package subscription

import (
	"testing"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
)

var start = time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

func day(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

func plan() catalog.Plan {
	return catalog.Plan{
		ID: "plan_m", Product: "prod_up", Version: "ver_1", Title: "Monthly",
		Price:           moneyv1.MustPositive(moneyv1.AssetTON, 5_000_000_000),
		Term:            catalog.Term{Days: 30},
		Renewable:       true,
		GracePeriodDays: 3,
	}
}

func mustStart(t *testing.T) Subscription {
	t.Helper()
	s, err := Start("sub_1", "user_1", plan(), "ver_1", start)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	return s
}

func TestStartSetsTheTermAndGrace(t *testing.T) {
	s := mustStart(t)

	if !s.ExpiresAt.Equal(start.Add(day(30))) {
		t.Fatalf("expires at %s, want 30 days after start", s.ExpiresAt)
	}
	if !s.GraceUntil.Equal(start.Add(day(33))) {
		t.Fatalf("grace until %s, want 3 days after expiry", s.GraceUntil)
	}
}

func TestStateOverTheLifetime(t *testing.T) {
	s := mustStart(t)

	cases := []struct {
		when time.Time
		want State
	}{
		{start, StateActive},
		{start.Add(day(29)), StateActive},
		{start.Add(day(30)), StateGrace},
		{start.Add(day(32)), StateGrace},
		{start.Add(day(33)), StateExpired},
		{start.Add(day(100)), StateExpired},
	}
	for _, c := range cases {
		if got := s.StateAt(c.when); got != c.want {
			t.Errorf("at %s: state = %s, want %s", c.when.Sub(start), got, c.want)
		}
	}
}

func TestGracePeriodKeepsTheServiceRunning(t *testing.T) {
	s := mustStart(t)

	if !s.IsRunnable(start.Add(day(31))) {
		t.Fatal("grace means the service keeps working while the customer pays late")
	}
	if s.IsRunnable(start.Add(day(34))) {
		t.Fatal("once grace is over the instance is due for teardown")
	}
}

// ── the renewal arithmetic that causes support tickets when it is wrong ────

func TestRenewingEarlyKeepsTheTimeAlreadyPaidFor(t *testing.T) {
	s := mustStart(t)

	// Ten days left, and the customer renews now.
	renewedAt := start.Add(day(20))
	next, err := s.Renew(plan(), renewedAt)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}

	want := start.Add(day(60)) // the original 30 plus another 30
	if !next.ExpiresAt.Equal(want) {
		t.Fatalf("expires at %s, want %s: renewing early must not throw away the remaining term",
			next.ExpiresAt.Sub(start), want.Sub(start))
	}
	if next.Renewals != 1 {
		t.Fatalf("renewals = %d", next.Renewals)
	}
}

func TestRenewingDuringGraceRunsFromTheRenewal(t *testing.T) {
	s := mustStart(t)

	// One day into the grace period: the paid term has already lapsed. The new
	// term runs from the renewal, so the grace day was a free courtesy rather
	// than a day deducted from what the customer just bought.
	renewedAt := start.Add(day(31))
	next, err := s.Renew(plan(), renewedAt)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if !next.ExpiresAt.Equal(renewedAt.Add(day(30))) {
		t.Fatalf("expires at %s, want a full 30 days from the renewal", next.ExpiresAt.Sub(start))
	}
}

func TestRenewingAfterLapseStartsFresh(t *testing.T) {
	s := mustStart(t)

	// Long past grace. There is no term left to extend, and back-dating one
	// would hand the customer time they never paid for.
	renewedAt := start.Add(day(100))
	next, err := s.Renew(plan(), renewedAt)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if !next.ExpiresAt.Equal(renewedAt.Add(day(30))) {
		t.Fatalf("expires at %s, want 30 days from the renewal", next.ExpiresAt.Sub(start))
	}
}

func TestRenewalMovesGraceWithIt(t *testing.T) {
	s := mustStart(t)
	next, err := s.Renew(plan(), start.Add(day(20)))
	if err != nil {
		t.Fatal(err)
	}
	if !next.GraceUntil.Equal(next.ExpiresAt.Add(day(3))) {
		t.Fatal("grace must follow the new expiry")
	}
}

func TestRenewalRefusesTheWrongPlanAndNonRenewablePlans(t *testing.T) {
	s := mustStart(t)

	other := plan()
	other.ID = "plan_y"
	if _, err := s.Renew(other, start.Add(day(10))); err == nil {
		t.Fatal("renewing onto a different plan must be refused: sell a new subscription instead")
	}

	fixed := plan()
	fixed.Renewable = false
	if _, err := s.Renew(fixed, start.Add(day(10))); err == nil {
		t.Fatal("a non-renewable plan must not renew")
	}
}

// ── cancellation ───────────────────────────────────────────────────────────

func TestCancellingDoesNotShortenThePaidTerm(t *testing.T) {
	s := mustStart(t)

	cancelled, err := s.Cancel(start.Add(day(5)))
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}

	// Five days in, twenty-five still paid for.
	if got := cancelled.StateAt(start.Add(day(10))); got != StateActive {
		t.Fatalf("state = %s, want active: cancelling means do not renew, not stop now", got)
	}
	if !cancelled.IsRunnable(start.Add(day(10))) {
		t.Fatal("a cancelled subscription keeps running until its term ends")
	}
	if !cancelled.ExpiresAt.Equal(s.ExpiresAt) {
		t.Fatal("cancelling must not move the expiry")
	}

	// Only once the term and grace are gone does it read as cancelled.
	if got := cancelled.StateAt(start.Add(day(40))); got != StateCancelled {
		t.Fatalf("state = %s, want cancelled", got)
	}
	if cancelled.WillRenew() {
		t.Fatal("a cancelled subscription must not be up for renewal")
	}
}

func TestACancelledSubscriptionCannotBeRenewed(t *testing.T) {
	s := mustStart(t)
	cancelled, _ := s.Cancel(start.Add(day(5)))

	if _, err := cancelled.Renew(plan(), start.Add(day(10))); err == nil {
		t.Fatal("a cancelled subscription must not renew, even while still active")
	}
	if _, err := cancelled.Cancel(start.Add(day(6))); err == nil {
		t.Fatal("cancelling twice must be refused")
	}
}

func TestRemainingTerm(t *testing.T) {
	s := mustStart(t)
	if got := s.RemainingTerm(start.Add(day(10))); got != day(20) {
		t.Fatalf("remaining = %s, want 20 days", got)
	}
	if got := s.RemainingTerm(start.Add(day(40))); got != 0 {
		t.Fatalf("remaining = %s, want 0 once expired", got)
	}
}

func TestStartValidatesItsInputs(t *testing.T) {
	bad := plan()
	bad.Term = catalog.Term{Days: 0}
	if _, err := Start("sub_1", "user_1", bad, "ver_1", start); err == nil {
		t.Fatal("a plan with no term must be refused")
	}
	if _, err := Start("", "user_1", plan(), "ver_1", start); err == nil {
		t.Fatal("an id is required")
	}
	if _, err := Start("sub_1", "", plan(), "ver_1", start); err == nil {
		t.Fatal("a user is required")
	}
	if _, err := Start("sub_1", "user_1", plan(), "", start); err == nil {
		t.Fatal("a version is required: a subscription must remember what it was sold")
	}
	if _, err := Start("sub_1", "user_1", plan(), "ver_1", time.Time{}); err == nil {
		t.Fatal("a start time is required")
	}
}

func TestZeroGraceMeansExpiryIsImmediate(t *testing.T) {
	p := plan()
	p.GracePeriodDays = 0
	s, err := Start("sub_1", "user_1", p, "ver_1", start)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.StateAt(start.Add(day(30))); got != StateExpired {
		t.Fatalf("state = %s, want expired with no grace", got)
	}
}
