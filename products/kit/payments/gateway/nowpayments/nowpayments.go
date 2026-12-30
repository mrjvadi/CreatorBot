// Package nowpayments drives NOWPayments with the owner's API key: a USD
// invoice, paid in any coin on its page.
//
// Documents: the official SDK https://github.com/NowPaymentsIO/nowpayments-sdk-nodejs
// (read 2026-12-27: /v1/invoice, /v1/payment/{id}, the x-nowpayments-sig
// HMAC-SHA512 over the payload with keys sorted at every level, the payment
// statuses) and the Postman reference
// https://documenter.getpostman.com/view/7907941/2s93JusNJt, whose pages could
// not be read as text. The rest follows amo-bot (MIT),
// app/Modules/Payments/Drivers/NowPayments.
//
// An invoice can take several payments (other coins, a deposit sent again).
// Listing them needs an account login, so their ids come from the signed IPN
// notices: the engine keeps them and passes them back in Opened.Named. One
// payment paid in full pays the order; a short one holds it.
package nowpayments

import (
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

const (
	live    = "https://api.nowpayments.io/v1"
	sandbox = "https://api-sandbox.nowpayments.io/v1"
)

// Driver describes NOWPayments.
func Driver() gateway.Driver {
	return gwkit.Spec{
		I: gateway.Info{
			Kind: "nowpayments",
			Fields: []gateway.Field{
				gwkit.Secret("api_key"), gwkit.Secret("ipn_secret"),
				{Name: "coin", Kind: "text", Max: 20},
				// The owner's own toman per dollar; the engine reads it.
				{Name: "usd_rate", Kind: "number", Max: 100_000_000},
				gwkit.Switch("sandbox"),
			},
			Currency: "USD", PublicAddress: true, Page: time.Hour,
			Docs: "https://documenter.getpostman.com/view/7907941/2s93JusNJt",
		},
		Sandbox: func(c gateway.Config) bool { return gwkit.On(c, "sandbox") },
		Make: func(c gateway.Config, conn *gwkit.Conn) gateway.Gateway {
			base := live
			if gwkit.On(c, "sandbox") {
				base = sandbox
			}
			return &client{key: c["api_key"], secret: c["ipn_secret"], coin: c["coin"], base: base, conn: conn}
		},
	}
}

type client struct {
	key, secret, coin, base string
	conn                    *gwkit.Conn
}
