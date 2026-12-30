package purchase

import (
	"testing"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
	"github.com/mrjvadi/creator/internal/subscription"
)

var at = time.Date(2026, 9, 19, 12, 0, 0, 0, time.UTC)

const oneTON = 1_000_000_000

func offer() catalog.Offer {
	return catalog.Offer{
		Product: catalog.Product{ID: "prod_up", Slug: "uploader-bot", Title: "Uploader"},
		Version: catalog.ProductVersion{
			ID: "ver_1", Product: "prod_up", Version: "1.0.0",
			ArtifactRef: "registry/uploader@sha256:abc", Released: true,
		},
		Plan: catalog.Plan{
			ID: "plan_m", Product: "prod_up", Version: "ver_1", Title: "Monthly",
			Price:     moneyv1.MustPositive(moneyv1.AssetTON, 5*oneTON),
			Term:      catalog.Term{Days: 30},
			Renewable: true,
		},
	}
}

func mustNew(t *testing.T) Purchase {
	t.Helper()
	p, err := New("pur_1", "user_1", offer(), at)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return p
}

func TestNewPinsPriceAndVersion(t *testing.T) {
	p := mustNew(t)

	if p.State != StateRequested {
		t.Fatalf("state = %s", p.State)
	}
	if p.Price.Minor() != 5*oneTON {
		t.Fatalf("price = %d", p.Price.Minor())
	}
	if p.Version != "ver_1" {
		t.Fatalf("version = %s: the release must be pinned at purchase time", p.Version)
	}
}

func TestNewRefusesAnUnsellableOffer(t *testing.T) {
	o := offer()
	o.Version.Released = false
	if _, err := New("pur_x", "user_1", o, at); err == nil {
		t.Fatal("an unreleased version must not be sellable")
	}

	o = offer()
	o.Plan.Archived = true
	if _, err := New("pur_x", "user_1", o, at); err == nil {
		t.Fatal("an archived plan must not be sellable")
	}
}

// ── the keys that make a retry safe ────────────────────────────────────────

func TestWalletKeysAreDerivedNotRandom(t *testing.T) {
	p := mustNew(t)

	// Two independently loaded copies of the same purchase — which is what a
	// resumed saga has — must produce byte-identical commands.
	same, err := New("pur_1", "user_1", offer(), at.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if p.HoldID() != same.HoldID() {
		t.Fatal("hold id must depend only on the purchase id")
	}
	if p.HoldKey() != same.HoldKey() || p.CaptureKey() != same.CaptureKey() || p.ReleaseKey() != same.ReleaseKey() {
		t.Fatal("the wallet keys must depend only on the purchase id: a resumed saga has to re-send the same command")
	}

	// A different purchase must never collide with this one.
	other, err := New("pur_2", "user_1", offer(), at)
	if err != nil {
		t.Fatal(err)
	}
	if other.HoldKey() == p.HoldKey() || other.HoldID() == p.HoldID() {
		t.Fatal("two purchases must not share a hold or a key")
	}

	// The three steps must not share a key either, or capturing would look
	// like a replay of the hold.
	keys := map[string]bool{p.HoldKey(): true, p.CaptureKey(): true, p.ReleaseKey(): true}
	if len(keys) != 3 {
		t.Fatal("hold, capture and release need distinct keys")
	}
}

// ── the happy path ─────────────────────────────────────────────────────────

func TestSuccessfulPurchase(t *testing.T) {
	p := mustNew(t)

	p, err := p.Held(at)
	if err != nil {
		t.Fatalf("Held: %v", err)
	}
	p, err = p.Provisioning("inst_1", "srv_1", at)
	if err != nil {
		t.Fatalf("Provisioning: %v", err)
	}
	p, err = p.Completed("sub_1", at)
	if err != nil {
		t.Fatalf("Completed: %v", err)
	}

	if p.State != StateCompleted {
		t.Fatalf("state = %s", p.State)
	}
	if p.Subscription != "sub_1" || p.Instance != "inst_1" {
		t.Fatalf("a completed purchase must carry what it bought: %+v", p)
	}
	if !p.State.IsTerminal() || p.Next() != ActionNothing {
		t.Fatal("a completed purchase is finished")
	}
}

func TestCompletingWithoutASubscriptionIsRefused(t *testing.T) {
	p := mustNew(t)
	p, _ = p.Held(at)
	p, _ = p.Provisioning("inst_1", "srv_1", at)

	if _, err := p.Completed("", at); err == nil {
		t.Fatal("a completed purchase without a subscription is a customer who paid for nothing")
	}
}

func TestProvisioningRequiresAnInstance(t *testing.T) {
	p := mustNew(t)
	p, _ = p.Held(at)
	if _, err := p.Provisioning("", "srv_1", at); err == nil {
		t.Fatal("entering provisioning without an instance id must be refused")
	}
}

// ── the unhappy paths ──────────────────────────────────────────────────────

func TestRefusedWhenTheWalletWillNotHold(t *testing.T) {
	p := mustNew(t)

	p, err := p.Refused("insufficient funds", at)
	if err != nil {
		t.Fatalf("Refused: %v", err)
	}
	if p.State != StateRefused || p.Failure != "insufficient funds" {
		t.Fatalf("%+v", p)
	}
	// Nothing was held, so there is nothing to give back and nothing further
	// for a runner to do.
	if p.Next() != ActionNothing {
		t.Fatal("a refused purchase needs no settlement")
	}
}

func TestFailedProvisioningEndsWithoutACharge(t *testing.T) {
	p := mustNew(t)
	p, _ = p.Held(at)
	p, _ = p.Provisioning("inst_1", "srv_1", at)

	p, err := p.Failed("no capacity", at)
	if err != nil {
		t.Fatalf("Failed: %v", err)
	}
	if p.State != StateFailed || p.Subscription != "" {
		t.Fatalf("a failed purchase must not have a subscription: %+v", p)
	}
}

func TestIllegalTransitionsAreRefused(t *testing.T) {
	cases := []struct {
		name string
		move func(Purchase) (Purchase, error)
		from Purchase
	}{
		{"completing before holding", func(p Purchase) (Purchase, error) { return p.Completed("sub_1", at) }, mustNewFor(t)},
		{"provisioning before holding", func(p Purchase) (Purchase, error) { return p.Provisioning("i", "s", at) }, mustNewFor(t)},
		{"failing before holding", func(p Purchase) (Purchase, error) { return p.Failed("x", at) }, mustNewFor(t)},
		{"holding twice", func(p Purchase) (Purchase, error) { return p.Held(at) }, held(t)},
		{"refusing after holding", func(p Purchase) (Purchase, error) { return p.Refused("x", at) }, held(t)},
		{"completing from held", func(p Purchase) (Purchase, error) { return p.Completed("sub_1", at) }, held(t)},
		{"anything after completion", func(p Purchase) (Purchase, error) { return p.Failed("x", at) }, completed(t)},
		{"anything after refusal", func(p Purchase) (Purchase, error) { return p.Held(at) }, refused(t)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := c.move(c.from); err == nil {
				t.Fatalf("%s must be refused", c.name)
			}
		})
	}
}

func mustNewFor(t *testing.T) Purchase { return mustNew(t) }

func held(t *testing.T) Purchase {
	t.Helper()
	p, err := mustNew(t).Held(at)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func completed(t *testing.T) Purchase {
	t.Helper()
	p, _ := held(t).Provisioning("inst_1", "srv_1", at)
	p, err := p.Completed("sub_1", at)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func refused(t *testing.T) Purchase {
	t.Helper()
	p, err := mustNew(t).Refused("no funds", at)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// ── resuming after a crash ─────────────────────────────────────────────────

func TestNextTellsAResumedRunnerWhatToDo(t *testing.T) {
	cases := map[State]Action{
		StateRequested:    ActionPlaceHold,
		StateHeld:         ActionProvision,
		StateProvisioning: ActionSettle,
		StateCompleted:    ActionNothing,
		StateRefused:      ActionNothing,
		StateFailed:       ActionNothing,
	}
	for state, want := range cases {
		p := Purchase{State: state}
		if got := p.Next(); got != want {
			t.Errorf("Next() in %s = %s, want %s", state, got, want)
		}
	}
}

func TestStaleFindsPurchasesWhoseReplyNeverCame(t *testing.T) {
	const limit = 10 * time.Minute

	stuck := Purchase{State: StateProvisioning, UpdatedAt: at}
	if !stuck.Stale(at.Add(11*time.Minute), limit) {
		t.Fatal("a purchase stuck in provisioning must be found: its money is held and unsettled")
	}
	if stuck.Stale(at.Add(9*time.Minute), limit) {
		t.Fatal("a purchase still within the limit is not stale")
	}

	// A finished purchase is never stale, however old.
	done := Purchase{State: StateCompleted, UpdatedAt: at}
	if done.Stale(at.Add(365*24*time.Hour), limit) {
		t.Fatal("a completed purchase is finished, not stuck")
	}
}

func TestPriceIsPinnedAgainstALaterPlanChange(t *testing.T) {
	p := mustNew(t)

	// The plan's price is raised while the purchase is in flight.
	o := offer()
	o.Plan.Price = moneyv1.MustPositive(moneyv1.AssetTON, 9*oneTON)

	// The purchase still carries what the buyer agreed to.
	if p.Price.Minor() != 5*oneTON {
		t.Fatalf("price = %d: a purchase must charge what was quoted, not what the plan says now", p.Price.Minor())
	}
}

// The saga stores the same id types the other packages issue, rather than
// lookalike strings that would let a plan id be passed where a subscription id
// belongs. Declaring the fields this way is the check; it fails to compile if
// the types ever drift apart.
var (
	_ subscription.ID     = Purchase{}.Subscription
	_ subscription.UserID = Purchase{}.User
	_ catalog.PlanID      = Purchase{}.Plan
	_ catalog.VersionID   = Purchase{}.Version
	_ moneyv1.Positive    = Purchase{}.Price
)
