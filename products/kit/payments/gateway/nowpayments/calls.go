package nowpayments

import (
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/mrjvadi/products/kit/payments/gateway"
	"github.com/mrjvadi/products/kit/payments/gateway/internal/gwkit"
)

var (
	idRe  = regexp.MustCompile(`^[A-Za-z0-9]{1,32}$`)
	usdRe = regexp.MustCompile(`^\d{1,9}(\.\d{1,8})?$`)
	decRe = regexp.MustCompile(`^\d{1,20}(\.\d{1,30})?([eE][+-]?\d{1,2})?$`)
)

// decimal reads a non-negative amount; nil when it cannot be read.
func decimal(s string) *big.Rat {
	if len(s) > 64 || !decRe.MatchString(s) {
		return nil
	}
	r, ok := new(big.Rat).SetString(s) //nolint:gosec // length and exponent bounded above
	if !ok {
		return nil
	}
	return r
}

func (c *client) call(ctx context.Context, method, path string, in any) (gwkit.Res, error) {
	return c.conn.Do(ctx, method, c.base+path, gwkit.Req{JSON: in, Header: map[string]string{"x-api-key": c.key}})
}

func (c *client) Open(ctx context.Context, o gateway.Order) (gateway.Page, error) {
	usd := decimal(o.Amount)
	if !usdRe.MatchString(o.Amount) || usd == nil || usd.Sign() <= 0 {
		return gateway.Page{}, c.conn.Refused("amount", false, "")
	}
	if !strings.HasPrefix(o.WebhookURL, "https://") {
		return gateway.Page{}, c.conn.Refused("public_address", true, "")
	}
	in := map[string]any{
		"price_amount": json.Number(o.Amount), "price_currency": "usd",
		"order_id": o.ID, "order_description": o.Description,
		"ipn_callback_url": o.WebhookURL, "success_url": o.ReturnURL,
		"cancel_url": o.ReturnURL, "partially_paid_url": o.ReturnURL,
	}
	if c.coin != "" {
		in["pay_currency"] = strings.ToLower(c.coin)
	}
	res, err := c.call(ctx, http.MethodPost, "/invoice", in)
	if err != nil {
		return gateway.Page{}, err
	}
	if res.Status == http.StatusBadRequest {
		return gateway.Page{}, c.conn.Refused(res.Body.Str("code"), false, res.Body.Message())
	}
	id := gwkit.ID(res.Body.Text("id"), idRe)
	url := gwkit.PageURL(res.Body.Str("invoice_url"), "nowpayments.io")
	if !res.OK() || id == "" || url == "" {
		return gateway.Page{}, c.conn.Unavailable("no invoice")
	}
	return gateway.Page{URL: url, Reference: id, Kept: map[string]string{"usd": o.Amount}}, nil
}

// outcome of one payment of the invoice, in the order they win.
const (
	isPaid = iota
	isHeld
	isMoneyIn
	isWaiting
	isOver
)

func (c *client) Check(ctx context.Context, p gateway.Opened) (gateway.Verdict, error) {
	want := p.Kept["usd"]
	if want == "" {
		want = p.Order.Amount
	}
	usd := decimal(want)
	if !idRe.MatchString(p.Reference) || usd == nil {
		return gateway.Verdict{}, c.conn.Unavailable("nothing to ask with")
	}
	best, reason, ref, asked := isOver+1, "", "", 0
	var failed error
	for _, id := range p.Named {
		if !idRe.MatchString(id) {
			continue
		}
		asked++
		state, why, err := c.payment(ctx, p, id, usd)
		if err != nil {
			failed = err
			continue
		}
		if state < best {
			best, reason, ref = state, why, id
		}
	}
	switch {
	case best == isPaid:
		return gwkit.Paid(ref), nil
	case best == isHeld:
		v := gwkit.Held(reason)
		v.Reference = ref
		return v, nil
	case best == isMoneyIn:
		return gwkit.MoneyIn(), nil
	case failed != nil:
		return gateway.Verdict{}, failed
	case asked == 0:
		return gwkit.Unasked(), nil
	}
	// Waiting, or everything heard is over: another coin may still come.
	return gwkit.Waiting(), nil
}

func (c *client) payment(ctx context.Context, p gateway.Opened, id string, usd *big.Rat) (int, string, error) {
	res, err := c.call(ctx, http.MethodGet, "/payment/"+id, nil)
	if err != nil {
		return 0, "", err
	}
	b := res.Body
	if res.Status != http.StatusOK || b.Text("payment_id") != id || b.Str("payment_status") == "" {
		return 0, "", c.conn.Unavailable("payment " + strconv.Itoa(res.Status))
	}
	if why := foreign(p, b, usd); why != "" {
		return isHeld, why, nil
	}
	state, why, known := judge(b)
	if !known {
		return 0, "", c.conn.Unavailable("unknown status")
	}
	return state, why, nil
}

// foreign says how a payment is not of this invoice, order or dollar price.
func foreign(p gateway.Opened, b gwkit.Obj, usd *big.Rat) string {
	price := decimal(b.Text("price_amount"))
	switch order := b.Text("order_id"); {
	case b.Text("invoice_id") != p.Reference || order != "" && order != p.Order.ID:
		return gwkit.HeldOrder
	case !strings.EqualFold(b.Str("price_currency"), "usd") || price == nil || price.Cmp(usd) != 0:
		return gwkit.HeldAmount
	}
	return ""
}

// money is what a payment says about its coin.
type money struct {
	came bool // some arrived
	full bool // all that was asked
}

func moneyOf(b gwkit.Obj) money {
	ask, paid := decimal(b.Text("pay_amount")), decimal(b.Text("actually_paid"))
	return money{
		// Money came when it says so, or says something that cannot be read.
		came: paid != nil && paid.Sign() > 0 || paid == nil && b["actually_paid"] != nil,
		full: ask != nil && ask.Sign() > 0 && paid != nil && paid.Cmp(ask) >= 0,
	}
}

// repeated is a deposit sent again, or in another coin.
func repeated(b gwkit.Obj) bool {
	parent := b.Text("parent_payment_id")
	return parent != "" && parent != "0" || strings.EqualFold(b.Str("origin_type"), "REPEATED")
}

// judge reads one payment of this invoice; known is false for a status that
// means nothing to us.
func judge(b gwkit.Obj) (outcome int, reason string, known bool) {
	outcome, reason, known = byStatus(b.Str("payment_status"), moneyOf(b))
	// A repeated deposit never pays by itself once it came to something.
	coming := outcome == isWaiting || outcome == isMoneyIn
	if repeated(b) && !coming && outcome != isOver {
		return isHeld, gwkit.HeldRepeated, true
	}
	return outcome, reason, known
}

func byStatus(status string, m money) (int, string, bool) {
	switch status {
	case "waiting":
		return isWaiting, "", true
	case "confirming", "confirmed", "sending":
		return isMoneyIn, "", true
	case "finished":
		if m.full {
			return isPaid, "", true
		}
		return isHeld, gwkit.HeldPartial, true
	case "partially_paid":
		return isHeld, gwkit.HeldPartial, true
	case "refunded":
		return isOver, "", true
	case "expired", "failed":
		if m.came {
			return isHeld, gwkit.HeldPartial, true
		}
		return isOver, "", true
	}
	if m.came {
		return isHeld, gwkit.HeldUnproven, true
	}
	return 0, "", false
}
