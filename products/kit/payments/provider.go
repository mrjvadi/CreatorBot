package payments

import (
	"strconv"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

func (e *Engine) urls(m Method, d detail) (ret, hook string) {
	if e.c.PublicURL != "" {
		return e.c.PublicURL + "/pay/r/" + d.Token, e.c.PublicURL + "/pay/h/" + m.Kind + "/" + m.PublicID
	}
	if e.c.BotUser != "" {
		return "https://t.me/" + e.c.BotUser, ""
	}
	return "https://t.me", ""
}

// keptAmount carries the amount in the provider's currency to later checks.
const keptAmount = "_amount"

func (e *Engine) order(m Method, d detail) gateway.Order {
	ret, hook := e.urls(m, d)
	return gateway.Order{ID: d.ProviderOrder, Toman: d.Price, Amount: d.Kept[keptAmount], Description: d.Title,
		ReturnURL: ret, WebhookURL: hook, UserID: d.User}
}

// dollars is toman at a rate, rounded up to cents.
func dollars(toman, rate int64) string {
	cents := toman / rate * 100
	rest := toman % rate * 100
	cents += rest / rate
	if rest%rate > 0 {
		cents++
	}
	frac := strconv.FormatInt(cents%100+100, 10)[1:]
	return strconv.FormatInt(cents/100, 10) + "." + frac
}
