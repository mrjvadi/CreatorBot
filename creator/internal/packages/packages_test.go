package packages

import (
	"errors"
	"testing"
	"time"

	moneyv1 "github.com/mrjvadi/platform-contracts/money/v1"

	"github.com/mrjvadi/creator/internal/catalog"
)

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func plan() Plan {
	return Plan{ID: "pp1", Title: "Four", Price: moneyv1.MustPositive(moneyv1.AssetTON, 2_000_000_000),
		Term: catalog.Term{Days: 30}, Renewable: true, GraceDays: 3, MaxBots: 4, RAMMB: 240, CPUMillis: 400,
		Products: []string{"uploader"}}
}

func TestPlanValidation(t *testing.T) {
	if err := plan().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*Plan){
		"no bots":    func(p *Plan) { p.MaxBots = 0 },
		"no ram":     func(p *Plan) { p.RAMMB = 0 },
		"no cpu":     func(p *Plan) { p.CPUMillis = 0 },
		"not TON":    func(p *Plan) { p.Price = moneyv1.MustPositive("USD", 5) },
		"no price":   func(p *Plan) { p.Price = moneyv1.Positive{} },
		"long term":  func(p *Plan) { p.Term.Days = 99999 },
		"free+price": func(p *Plan) { p.Free = true },
	} {
		p := plan()
		mut(&p)
		if p.Validate() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	free := plan()
	free.Free, free.Price = true, moneyv1.Positive{}
	if err := free.Validate(); err != nil {
		t.Fatalf("free package: %v", err)
	}
}

func TestFitsNamesTheLimitThatIsFull(t *testing.T) {
	pl := plan()
	pk, _ := Start("pk1", "user:1", pl, t0)
	now := t0.Add(time.Hour)
	cases := []struct {
		name    string
		used    Usage
		product catalog.ProductID
		want    Reason
	}{
		{"fits", Usage{3, 180, 300}, "uploader", ""},
		{"bots", Usage{4, 100, 100}, "uploader", ReasonBots},
		{"ram", Usage{2, 200, 100}, "uploader", ReasonRAM},
		{"cpu", Usage{2, 120, 350}, "uploader", ReasonCPU},
		{"product", Usage{0, 0, 0}, "guardian", ReasonNotAllowed},
	}
	for _, c := range cases {
		err := Fits(pl, pk, c.used, c.product, 60, 100, now)
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		var r *Refusal
		if !errors.As(err, &r) || r.Reason != c.want {
			t.Errorf("%s: got %v, want %s", c.name, err, c.want)
		}
	}
	// grace and expiry take no new bots
	for _, at := range []time.Time{pk.ExpiresAt.Add(time.Hour), pk.GraceUntil.Add(time.Hour)} {
		var r *Refusal
		if err := Fits(pl, pk, Usage{}, "uploader", 60, 100, at); !errors.As(err, &r) || r.Reason != ReasonExpired {
			t.Errorf("at %v: %v", at, err)
		}
	}
	// all products when the list is empty
	pl.Products = nil
	if err := Fits(pl, pk, Usage{}, "anything", 60, 100, now); err != nil {
		t.Fatal(err)
	}
}

func TestRenewExtendsFromTheLaterOfExpiryAndNow(t *testing.T) {
	pl := plan()
	pk, _ := Start("pk1", "user:1", pl, t0)
	early, err := pk.Renew(pl, t0.Add(24*time.Hour))
	if err != nil || !early.ExpiresAt.Equal(pk.ExpiresAt.Add(30*24*time.Hour)) || early.Renewals != 1 {
		t.Fatalf("early renewal: %+v %v", early, err)
	}
	late, _ := pk.Renew(pl, pk.GraceUntil.Add(48*time.Hour))
	if !late.ExpiresAt.Equal(pk.GraceUntil.Add(48 * time.Hour).Add(30 * 24 * time.Hour)) {
		t.Fatalf("late renewal starts from now: %v", late.ExpiresAt)
	}
	if !early.GraceUntil.Equal(early.ExpiresAt.Add(3 * 24 * time.Hour)) {
		t.Fatal("grace follows the new expiry")
	}
	pk.CancelledAt = t0
	if _, err := pk.Renew(pl, t0); err == nil {
		t.Fatal("a cancelled package renewed")
	}
	pl.Renewable = false
	pk.CancelledAt = time.Time{}
	if _, err := pk.Renew(pl, t0); err == nil {
		t.Fatal("a non-renewable plan renewed")
	}
}
