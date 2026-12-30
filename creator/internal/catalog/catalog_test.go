package catalog

import (
	"strings"
	"testing"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"
)

var at = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func ton(minor int64) moneyv1.Positive { return moneyv1.MustPositive(moneyv1.AssetTON, minor) }

func product() Product {
	return Product{ID: "prod_1", Slug: "echo", Title: "Echo Bot", CreatedAt: at}
}

func version() ProductVersion {
	return ProductVersion{
		ID: "ver_1", Product: "prod_1", Version: "1.0.0",
		ArtifactRef: "registry/echo@sha256:abc", Released: true, CreatedAt: at,
	}
}

func plan() Plan {
	return Plan{
		ID: "plan_1", Product: "prod_1", Version: "ver_1", Title: "Pro monthly",
		Price: ton(2_500_000_000), Term: Term{Days: 30},
		Renewable: true, GracePeriodDays: 3, CreatedAt: at,
	}
}

func offer() Offer { return Offer{Product: product(), Version: version(), Plan: plan()} }

// ── slugs ──────────────────────────────────────────────────────────────────

func TestASlugIsSomethingThatFitsInAURL(t *testing.T) {
	// The slug is how a product is named in a link and in a bot command. One
	// with a space or a slash in it breaks both, and it breaks them somewhere
	// far from here.
	for _, bad := range []string{"", "Echo", "echo bot", "echo/bot", "echo.bot", "echo_bot"} {
		p := product()
		p.Slug = bad
		if err := p.Validate(); err == nil {
			t.Errorf("slug %q must be refused", bad)
		}
	}
	for _, good := range []string{"echo", "echo-bot", "echo2"} {
		p := product()
		p.Slug = good
		if err := p.Validate(); err != nil {
			t.Errorf("slug %q should be fine: %v", good, err)
		}
	}
}

// ── what creator is allowed to know about an image ─────────────────────────

func TestAVersionMustNameAnArtifactAndNothingMore(t *testing.T) {
	// Creator references an approved artifact. It never builds, stores or
	// approves one, and nothing on this type would let it (CB-03).
	v := version()
	v.ArtifactRef = ""
	if err := v.Validate(); err == nil {
		t.Fatal("a version with no artifact is a version of nothing")
	}
}

// ── prices and terms ───────────────────────────────────────────────────────

func TestAPlanCannotBeFree(t *testing.T) {
	// Not a policy about pricing — a consequence of the money type. A free
	// plan is a different thing with a different lifecycle, and expressing it
	// as a zero charge would put a zero through the payment path.
	p := plan()
	p.Price = moneyv1.Positive{}
	if err := p.Validate(); err == nil {
		t.Fatal("a plan with no price must be refused")
	}
}

func TestATermHasToBeAStretchOfTimeSomeoneCouldLiveIn(t *testing.T) {
	for _, days := range []int{0, -1, -30, 3651} {
		term := Term{Days: days}
		if err := term.Validate(); err == nil {
			t.Errorf("a term of %d days must be refused", days)
		}
	}
	if err := (Term{Days: 1}).Validate(); err != nil {
		t.Errorf("a one-day term is legitimate: %v", err)
	}
	if got := (Term{Days: 30}).Duration(); got != 30*24*time.Hour {
		t.Errorf("30 days came out as %v", got)
	}
}

func TestGracePeriodIsBoundedBothWays(t *testing.T) {
	p := plan()
	p.GracePeriodDays = -1
	if err := p.Validate(); err == nil {
		t.Error("a negative grace period would end before the term does")
	}
	p.GracePeriodDays = 91
	if err := p.Validate(); err == nil {
		t.Error("a grace period longer than the schema allows must be refused here too")
	}
	p.GracePeriodDays = 0
	if err := p.Validate(); err != nil {
		t.Errorf("no grace period is a legitimate choice: %v", err)
	}
	if got := plan().GracePeriod(); got != 3*24*time.Hour {
		t.Errorf("grace came out as %v", got)
	}
}

// ── the one check the purchase path depends on ─────────────────────────────

func TestSellableRefusesEveryReasonNotToSell(t *testing.T) {
	cases := []struct {
		name    string
		corrupt func(*Offer)
		says    string
	}{
		{"an archived product", func(o *Offer) { o.Product.Archived = true }, "archived"},
		{"an archived plan", func(o *Offer) { o.Plan.Archived = true }, "archived"},
		{"an unreleased version", func(o *Offer) { o.Version.Released = false }, "released"},
		{"a plan for another product", func(o *Offer) { o.Plan.Product = "prod_other" }, "product"},
		{"a version of another product", func(o *Offer) { o.Version.Product = "prod_other" }, "product"},
		{"a plan selling another version", func(o *Offer) { o.Plan.Version = "ver_other" }, "version"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := offer()
			c.corrupt(&o)
			err := o.Sellable()
			if err == nil {
				t.Fatalf("%s must not be sellable", c.name)
			}
			if !strings.Contains(strings.ToLower(err.Error()), c.says) {
				t.Errorf("the refusal should say why, got %q", err)
			}
		})
	}
}

func TestACleanOfferIsSellable(t *testing.T) {
	if err := offer().Sellable(); err != nil {
		t.Fatalf("a released plan on a live product should sell: %v", err)
	}
}

func TestAnOfferAssembledFromThreeUnrelatedThingsIsCaught(t *testing.T) {
	// This is the one that matters. Product, version and plan are read
	// together precisely so that a plan pointing at a version of a different
	// product cannot be sold — a buyer would be charged for one thing and
	// handed another.
	o := offer()
	o.Version = ProductVersion{
		ID: "ver_other", Product: "prod_other", Version: "9.9.9",
		ArtifactRef: "registry/something-else@sha256:def", Released: true, CreatedAt: at,
	}
	o.Plan.Version = "ver_other"
	if err := o.Sellable(); err == nil {
		t.Fatal("a plan selling another product's version must not be sellable")
	}
}

func TestAVersionCannotNeedNegativeMemory(t *testing.T) {
	v := ProductVersion{ID: "ver_1", Product: "prod_1", Version: "1.0.0", ArtifactRef: "registry/echo@sha256:abc", MemoryMB: -1}
	if err := v.Validate(); err == nil {
		t.Fatal("negative memory accepted")
	}
	v.MemoryMB = 0
	if err := v.Validate(); err != nil {
		t.Fatalf("zero means the default and must be valid: %v", err)
	}
}
