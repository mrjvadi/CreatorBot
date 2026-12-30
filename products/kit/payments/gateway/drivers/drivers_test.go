package drivers_test

import (
	"encoding/json"
	"io/fs"
	"strings"
	"testing"

	"github.com/mrjvadi/products/kit/lang"
	"github.com/mrjvadi/products/kit/payments/gateway/drivers"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

var kinds = []string{"zarinpal", "zibal", "nextpay", "bitpayir", "vandar", "payping", "aqayepardakht",
	"nowpayments", "bluepal", "aban", "cubepay", "variza", "rialit", "rikhtam"}

func TestRegistry(t *testing.T) {
	all := drivers.All()
	if len(all) != len(kinds) {
		t.Fatal(len(all))
	}
	for i, d := range all {
		info := d.Info()
		got, ok := drivers.Get(info.Kind)
		if info.Kind != kinds[i] || !ok || got.Info().Kind != info.Kind {
			t.Fatal(info.Kind)
		}
		if info.Docs == "" || info.Page <= 0 || info.Currency == "" {
			t.Error(info.Kind, "is not described")
		}
		if d.Validate(nil) == nil {
			t.Error(info.Kind, "takes an empty form")
		}
		if _, err := d.New(nil, nil); err == nil {
			t.Error(info.Kind, "is made without credentials")
		}
	}
	if _, ok := drivers.Get("nope"); ok {
		t.Fatal("unknown kind")
	}
}

func TestTexts(t *testing.T) {
	if _, err := lang.New(nil, drivers.Locales()); err != nil {
		t.Fatal(err)
	}
	reasons := []string{gwkit.HeldAmount, gwkit.HeldOrder, gwkit.HeldPartial, gwkit.HeldUnproven, gwkit.HeldUnverified, gwkit.HeldRepeated, "pay.held.credentials"}
	var want []string
	want = append(want, "pay.gw.unproven")
	want = append(want, reasons...)
	for _, d := range drivers.All() {
		p := "pay." + d.Info().Kind + "."
		want = append(want, p+"label", p+"note")
		for _, f := range d.Info().Fields {
			want = append(want, p+f.Name, p+f.Name+".help")
		}
	}
	for _, code := range []string{"fa", "en"} {
		raw, err := fs.ReadFile(drivers.Locales(), code+".json")
		if err != nil {
			t.Fatal(err)
		}
		var file struct{ Messages map[string]string }
		if err := json.Unmarshal(raw, &file); err != nil {
			t.Fatal(err)
		}
		for _, k := range want {
			if strings.TrimSpace(file.Messages[k]) == "" {
				t.Errorf("%s: %s is missing", code, k)
			}
		}
		if len(file.Messages) != len(want) {
			t.Errorf("%s: %d texts, %d used", code, len(file.Messages), len(want))
		}
		if strings.ContainsAny(string(raw), "\u06f0\u06f1\u06f2\u06f3\u06f4\u06f5\u06f6\u06f7\u06f8\u06f9") {
			t.Errorf("%s: Persian digits", code)
		}
	}
}
