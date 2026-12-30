package payments

import (
	"net/http"
	"slices"
	"strings"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

// Field names of the built-in methods.
const (
	FieldSMS        = "sms"              // card: confirm by the bank's SMS
	FieldDeadline   = "deadline_minutes" // card: how long a sum and its room are held
	FieldForAppKey  = "forapp_key"
	FieldRikhtamKey = "rikhtam_key"
	FieldRate       = "rate"    // stars: minor units of the price per star
	FieldAddress    = "address" // ton, tron
	FieldUSDRate    = "usd_rate"
)

// KindInfo describes a kind of method for the panel's form.
type KindInfo struct {
	Kind          string
	Fields        []gateway.Field
	Min, Max      int64
	Currency      string
	Online        bool
	PublicAddress bool
	Docs          string
	// Unproven: written without the provider's document; the panel warns.
	Unproven bool
	// CanTest: the provider has a connection test.
	CanTest bool
}

// builtin describes the kinds the engine has itself.
func builtin() map[string]KindInfo {
	return map[string]KindInfo{
		KindWallet: {Kind: KindWallet},
		KindCard: {Kind: KindCard, Fields: []gateway.Field{
			{Name: FieldSMS, Kind: "switch"},
			{Name: FieldDeadline, Kind: "number", Max: 1440},
			{Name: FieldForAppKey, Kind: "text", Secret: true, Max: 128},
			{Name: FieldRikhtamKey, Kind: "text", Secret: true, Max: 128},
		}},
		KindStars: {Kind: KindStars, Currency: "XTR", Fields: []gateway.Field{{Name: FieldRate, Kind: "number", Max: 1_000_000_000}}},
		KindTON:   {Kind: KindTON, Currency: "TON", Fields: []gateway.Field{{Name: FieldAddress, Kind: "text", Required: true, Max: 100}}},
		KindTRON:  {Kind: KindTRON, Currency: "TRON", Fields: []gateway.Field{{Name: FieldAddress, Kind: "text", Required: true, Max: 100}}},
	}
}

func (e *Engine) kind(kind string) (KindInfo, bool) {
	if k, ok := builtin()[kind]; ok {
		return k, true
	}
	d, ok := e.drivers[kind]
	if !ok {
		return KindInfo{}, false
	}
	i := d.Info()
	return KindInfo{Kind: i.Kind, Fields: i.Fields, Min: i.Min, Max: i.Max, Currency: i.Currency, Online: true,
		PublicAddress: i.PublicAddress, Docs: i.Docs, Unproven: i.Unproven, CanTest: canTest(d)}, true
}

// Kinds lists every kind a method can have, the built-in ones first.
func (e *Engine) Kinds() []KindInfo {
	var out []KindInfo
	for _, k := range []string{KindWallet, KindCard, KindStars, KindTON, KindTRON} {
		out = append(out, builtin()[k])
	}
	var online []string
	for k := range e.drivers {
		online = append(online, k)
	}
	slices.Sort(online)
	for _, k := range online {
		i, _ := e.kind(k)
		out = append(out, i)
	}
	return out
}

// canTest builds the driver's gateway from a made-up form to see whether it
// is a gateway.Tester. Nothing is sent.
func canTest(d gateway.Driver) bool {
	for _, filler := range []string{"x", "1", strings.Repeat("a", 36)} {
		c := gateway.Config{}
		for _, f := range d.Info().Fields {
			switch f.Kind {
			case "number":
				c[f.Name] = "1"
			case "switch":
				c[f.Name] = ""
			default:
				c[f.Name] = filler
			}
		}
		if g, err := d.New(c, &http.Client{}); err == nil {
			_, ok := g.(gateway.Tester)
			return ok
		}
	}
	return false
}
