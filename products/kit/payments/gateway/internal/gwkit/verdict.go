package gwkit

import (
	"math"
	"net/url"
	"strings"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

// Why a payment is held: catalogue keys.
const (
	HeldAmount     = "pay.held.amount"
	HeldOrder      = "pay.held.order"
	HeldPartial    = "pay.held.partial"
	HeldUnproven   = "pay.held.unproven"
	HeldUnverified = "pay.held.unverified"
	HeldRepeated   = "pay.held.repeated"
)

func Paid(ref string) gateway.Verdict {
	return gateway.Verdict{State: gateway.Paid, Reference: ref}
}
func Waiting() gateway.Verdict { return gateway.Verdict{State: gateway.Waiting} }
func MoneyIn() gateway.Verdict { return gateway.Verdict{State: gateway.Waiting, MoneyIn: true} }
func Closed() gateway.Verdict  { return gateway.Verdict{State: gateway.Closed} }

// Unasked is Waiting when there was nothing to ask with.
func Unasked() gateway.Verdict { return gateway.Verdict{State: gateway.Waiting, Unasked: true} }

func Held(reason string) gateway.Verdict {
	return gateway.Verdict{State: gateway.Held, Reason: reason}
}

// Rial converts toman for a provider that is asked in rial.
func Rial(toman int64) (int64, bool) {
	if toman <= 0 || toman > math.MaxInt64/10 {
		return 0, false
	}
	return toman * 10, true
}

// Toman converts rial, a part of a toman rounded up.
func Toman(rial int64) int64 {
	t := rial / 10
	if rial%10 > 0 {
		t++
	}
	return t
}

// Asked is the toman the payer was asked, the order's when nothing else was.
func Asked(p gateway.Opened) int64 {
	if p.Asked > 0 {
		return p.Asked
	}
	return p.Order.Toman
}

// PageURL is raw when it is an https page on one of the hosts or under it.
func PageURL(raw string, hosts ...string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return ""
	}
	h := strings.ToLower(u.Hostname())
	for _, host := range hosts {
		if h == host || strings.HasSuffix(h, "."+host) {
			return raw
		}
	}
	return ""
}

// Text cuts a description to the provider's length.
func Text(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max])
	}
	return s
}
