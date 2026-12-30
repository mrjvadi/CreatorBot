package payments_test

import (
	"strings"
	"testing"

	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/gateway/drivers"
)

func TestEveryLanguageHasEveryText(t *testing.T) {
	b, err := lang.New(nil, payments.Locales(), drivers.Locales())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Check(); err != nil {
		t.Error(err)
	}
	fa := b.Printer(lang.Default)
	// every key the engine hands out has a text
	keys := []string{payments.ReasonOff, payments.ReasonSwitch, payments.ReasonNoCard, payments.ReasonCardsFull,
		payments.ReasonNoKey, payments.ReasonNoAddress, payments.ReasonNoRate, payments.ReasonNoBox, payments.ReasonUnknown,
		payments.NoteUnrecognised, payments.NoteOld, payments.NoteOff, payments.NoteNone, payments.NoteSeveral,
		payments.NoteBlocked, payments.NoteDecided, payments.HeldCredentials, payments.HeldRepeated, payments.HeldAmount,
		payments.HeldPartial, payments.HeldOrder, payments.HeldSilent, "pay.gw.unproven"}
	for _, d := range drivers.All() {
		keys = append(keys, "pay."+d.Info().Kind+".label")
		for _, f := range d.Info().Fields {
			keys = append(keys, "pay."+d.Info().Kind+"."+f.Name)
		}
	}
	for _, k := range (&payments.Engine{}).Kinds()[:5] {
		keys = append(keys, "pay."+k.Kind+".label")
		for _, f := range k.Fields {
			keys = append(keys, "pay."+k.Kind+"."+f.Name, "pay."+k.Kind+"."+f.Name+".help")
		}
	}
	for _, k := range keys {
		if _, ok := b.Find(lang.Default, k); !ok {
			t.Errorf("no text for %s", k)
		}
	}
	for _, f := range payments.Features(b, "g") {
		if strings.Contains(f.Fa, "feature.") || f.Default || fa.T("feature.group.payments") == "" {
			t.Errorf("%+v", f)
		}
	}
}
