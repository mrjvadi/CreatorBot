// Package mirror keeps the one card and the one Stars rate a bot's earlier
// version read from its own settings in step with the engine's methods: after
// a rollback that version shows what the owner set on the payment pages, and
// what is changed in it comes back after the next upgrade.
package mirror

import (
	"context"
	"errors"
	"strconv"

	"github.com/mrjvadi/products/kit/payments"
)

// Values are what the earlier version reads.
type Values struct {
	Card, Holder string // Card "" turns card payment off
	Rate         int64  // minor units of the price per Star; 0 turns Stars off
}

// Settings is the bot's own place for them.
type Settings interface {
	// Load reads the values as they are and as last written here; had is false
	// before the first Save.
	Load(ctx context.Context) (now, last Values, had bool, err error)
	// Save writes the values and remembers them, both at once.
	Save(ctx context.Context, v Values) error
}

// Start runs before anything is served: what the settings say and the engine
// has not seen is applied to the engine, then the settings are written.
func Start(ctx context.Context, e *payments.Engine, s Settings) error {
	now, last, had, err := s.Load(ctx)
	if err != nil {
		return err
	}
	if err := takeCard(ctx, e, now, last, had); err != nil {
		return err
	}
	if !had || now.Rate != last.Rate {
		if err := takeRate(ctx, e, now.Rate); err != nil {
			return err
		}
	}
	return Write(ctx, e, s)
}

func takeCard(ctx context.Context, e *payments.Engine, now, last Values, had bool) error {
	switch {
	case !had: // the settings are all there is
		return e.SetSingleCard(ctx, now.Card, now.Holder)
	case now.Card == last.Card && now.Holder == last.Holder:
		return nil
	case now.Card == "": // switched off there
		return switchOff(ctx, e, payments.KindCard)
	}
	return e.ReplaceCard(ctx, last.Card, now.Card, now.Holder)
}

func takeRate(ctx context.Context, e *payments.Engine, rate int64) error {
	if rate <= 0 {
		return switchOff(ctx, e, payments.KindStars)
	}
	values := map[string]string{payments.FieldRate: strconv.FormatInt(rate, 10)}
	m, err := e.Method(ctx, payments.KindStars)
	switch {
	case errors.Is(err, payments.ErrNotFound):
		return e.Adopt(ctx, []payments.Adopted{{Kind: payments.KindStars, Enabled: true, Values: values}})
	case err != nil:
		return err
	}
	return save(ctx, e, m, true, values)
}

func switchOff(ctx context.Context, e *payments.Engine, kind string) error {
	m, err := e.Method(ctx, kind)
	switch {
	case errors.Is(err, payments.ErrNotFound), err == nil && !m.Enabled:
		return nil
	case err != nil:
		return err
	}
	return save(ctx, e, m, false, nil)
}

// save changes a method's switch and values, keeping the rest as the owner set it.
func save(ctx context.Context, e *payments.Engine, m payments.Method, on bool, values map[string]string) error {
	_, err := e.SaveMethod(ctx, payments.MethodInput{Kind: m.Kind, Label: m.Label, Enabled: on, Min: m.Min, Max: m.Max,
		Note: m.Note, MinAccountDays: m.MinAccountDays, AutoApproveMinutes: m.AutoApproveMinutes, Values: values,
		Version: m.Version})
	return err
}

// Write puts what the engine offers into the settings; call it after every
// change of the card or Stars methods.
func Write(ctx context.Context, e *payments.Engine, s Settings) error {
	v, err := current(ctx, e)
	if err != nil {
		return err
	}
	return s.Save(ctx, v)
}

// current is the first card that is on and the rate, both only while their
// method is on.
func current(ctx context.Context, e *payments.Engine) (Values, error) {
	var v Values
	switch m, err := e.Method(ctx, payments.KindStars); {
	case errors.Is(err, payments.ErrNotFound):
	case err != nil:
		return v, err
	case m.Enabled:
		v.Rate, _ = strconv.ParseInt(m.Values[payments.FieldRate], 10, 64)
	}
	m, err := e.Method(ctx, payments.KindCard)
	if errors.Is(err, payments.ErrNotFound) || err == nil && !m.Enabled {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	cards, err := e.Cards(ctx)
	for _, c := range cards {
		if c.Enabled {
			v.Card, v.Holder = c.Number, c.Holder
			break
		}
	}
	return v, err
}
