// Package drivers is the registry of the online gateways, with their texts.
package drivers

import (
	"embed"
	"io/fs"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/aban"
	"github.com/mrjvadi/products/kit/payments/gateway/aqayepardakht"
	"github.com/mrjvadi/products/kit/payments/gateway/bitpayir"
	"github.com/mrjvadi/products/kit/payments/gateway/bluepal"
	"github.com/mrjvadi/products/kit/payments/gateway/cubepay"
	"github.com/mrjvadi/products/kit/payments/gateway/nextpay"
	"github.com/mrjvadi/products/kit/payments/gateway/nowpayments"
	"github.com/mrjvadi/products/kit/payments/gateway/payping"
	"github.com/mrjvadi/products/kit/payments/gateway/rialit"
	"github.com/mrjvadi/products/kit/payments/gateway/rikhtam"
	"github.com/mrjvadi/products/kit/payments/gateway/vandar"
	"github.com/mrjvadi/products/kit/payments/gateway/variza"
	"github.com/mrjvadi/products/kit/payments/gateway/zarinpal"
	"github.com/mrjvadi/products/kit/payments/gateway/zibal"
)

// All lists the drivers in the order the panel offers them. The atlaspay
// package is left out: its domain showed a parked page on 2026-12-27, and an
// owner's key must not be sent to whoever holds it now. Add it here, with its
// texts, once the service is seen alive.
func All() []gateway.Driver {
	return []gateway.Driver{
		zarinpal.Driver(), zibal.Driver(), nextpay.Driver(), bitpayir.Driver(), vandar.Driver(),
		payping.Driver(), aqayepardakht.Driver(), nowpayments.Driver(), bluepal.Driver(),
		aban.Driver(), cubepay.Driver(), variza.Driver(), rialit.Driver(), rikhtam.Driver(),
	}
}

// Get is the driver of a kind.
func Get(kind string) (gateway.Driver, bool) {
	for _, d := range All() {
		if d.Info().Kind == kind {
			return d, true
		}
	}
	return nil, false
}

//go:embed locales/*.json
var locales embed.FS

// Locales are the drivers' texts, a source for lang.New.
func Locales() fs.FS {
	sub, err := fs.Sub(locales, "locales")
	if err != nil {
		panic(err) // the directory is embedded above
	}
	return sub
}
