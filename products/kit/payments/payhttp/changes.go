package payhttp

import (
	"context"
	"errors"
	"sort"

	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/card"
)

// The actions of a Change.
const (
	ChangedMethod      = "method"
	ChangedMethodOrder = "method_order"
	ChangedAccess      = "access"
	ChangedCard        = "card"
	ChangedCardRemoved = "card_removed"
	ChangedCardOrder   = "card_order"
)

// Change is one change the panel made, for the product's audit log. It names
// what changed and never carries a value: no secret and no card number.
type Change struct {
	Action string
	Kind   string   // the method
	ID     int64    // the card, or the payer on a list
	Fields []string // names of the changed fields, sorted
	// Method is the method as saved (ChangedMethod only).
	Method *payments.Method
}

func (a *Admin) changed(ctx context.Context, actor int64, c Change) {
	if a.Changed == nil {
		return
	}
	sort.Strings(c.Fields)
	// the change is stored: a caller who hangs up does not lose the record
	a.Changed(context.WithoutCancel(ctx), actor, c)
}

// before reads a method as it is about to be changed; a missing one is empty.
func (a *Admin) before(ctx context.Context, kind string) (payments.Method, error) {
	m, err := a.Engine.Method(ctx, kind)
	if errors.Is(err, payments.ErrNotFound) {
		return payments.Method{}, nil
	}
	return m, err
}

// methodFields names what a save changed. A secret field counts when a new
// value was sent or a stored one cleared.
func (a *Admin) methodFields(old, now payments.Method, in methodBody) []string {
	var out []string
	diff := func(name string, changed bool) {
		if changed {
			out = append(out, name)
		}
	}
	diff("label", old.Label != now.Label)
	diff("enabled", old.Enabled != now.Enabled)
	diff("min", old.Min != now.Min)
	diff("max", old.Max != now.Max)
	diff("note", old.Note != now.Note)
	diff("min_account_days", old.MinAccountDays != now.MinAccountDays)
	diff("auto_approve_minutes", old.AutoApproveMinutes != now.AutoApproveMinutes)
	cleared := map[string]bool{}
	for _, n := range in.Clear {
		cleared[n] = true
	}
	for _, k := range a.Engine.Kinds() {
		if k.Kind != now.Kind {
			continue
		}
		for _, f := range k.Fields {
			if f.Secret {
				diff(f.Name, in.Values[f.Name] != "" || cleared[f.Name])
				continue
			}
			diff(f.Name, old.Values[f.Name] != now.Values[f.Name])
		}
	}
	return out
}

// cardBefore is the card about to be changed; zero when it is new.
func (a *Admin) cardBefore(ctx context.Context, id int64) (payments.Card, error) {
	if id == 0 {
		return payments.Card{}, nil
	}
	cards, err := a.Engine.Cards(ctx)
	if err != nil {
		return payments.Card{}, err
	}
	for _, c := range cards {
		if c.ID == id {
			return c, nil
		}
	}
	return payments.Card{}, nil
}

func cardFields(old payments.Card, in cardBody) []string {
	var out []string
	number, err := card.Parse(in.Number)
	if old.ID == 0 || err == nil && number != old.Number {
		out = append(out, "number")
	}
	if old.Holder != in.Holder {
		out = append(out, "holder")
	}
	if old.Bank != in.Bank {
		out = append(out, "bank")
	}
	if old.DailyCap != in.DailyCap {
		out = append(out, "daily_cap")
	}
	if old.Enabled != in.Enabled {
		out = append(out, "enabled")
	}
	return out
}
