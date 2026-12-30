package bot

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/mrjvadi/products/kit/lang"

	"github.com/mrjvadi/nilagent/internal/agent"
	"github.com/mrjvadi/nilagent/internal/baseprog"
	"github.com/mrjvadi/nilagent/internal/format"
	"github.com/mrjvadi/nilagent/internal/prices"
)

// priceFor is how long a price read from the source is used again.
const priceFor = 5 * time.Minute

type quoted struct {
	p  baseprog.Price
	at time.Time
}

type priceCache struct {
	mu sync.Mutex
	m  map[string]quoted
}

// quote is an item's price, read at most once in priceFor.
func (b *Bot) quote(ctx context.Context, symbol string) (quoted, error) {
	b.prices.mu.Lock()
	defer b.prices.mu.Unlock()
	now := b.c.Now()
	if q, ok := b.prices.m[symbol]; ok && now.Sub(q.at) < priceFor {
		return q, nil
	}
	ctx, cancel := context.WithTimeout(ctx, quickTimeout)
	defer cancel()
	p, err := b.c.Tools.Prices.Toman(ctx, symbol)
	if err != nil {
		return quoted{}, err
	}
	if b.prices.m == nil {
		b.prices.m = map[string]quoted{}
	}
	b.prices.m[symbol] = quoted{p, now}
	return b.prices.m[symbol], nil
}

// priceAnswer writes the prices of items from the source itself: a line for
// each, with its time. ok is false when one could not be had.
func (b *Bot) priceAnswer(ctx context.Context, words lang.Printer, code string, items []string) (agent.Result, bool) {
	if b.c.Tools.Prices == nil || len(items) == 0 {
		return agent.Result{}, false
	}
	var lines []string
	var read time.Time
	for _, id := range items {
		asset, ok := prices.Find(id)
		if !ok {
			return agent.Result{}, false
		}
		q, err := b.quote(ctx, asset.Symbol)
		if err != nil {
			b.c.Log.Info("price", "err", err)
			return agent.Result{}, false
		}
		at := q.p.At
		if at.IsZero() {
			at = q.at
		}
		layout := "15:04"
		if b.c.Now().Sub(at) > prices.Stale {
			layout = "2006-01-02 15:04"
		}
		read = q.at
		lines = append(lines, words.T("price.line", lang.V{"name": assetName(asset, code),
			"value": prices.Grouped(q.p.Value), "time": at.In(b.c.Zone).Format(layout)}))
	}
	return agent.Result{Text: strings.Join(lines, "\n"), Tools: []string{"market_price"}, Kind: kindPrice, Items: items,
		CheckedAt: read, Stored: true}, true
}

// plainAsk are the items of a message that only asks for prices; none when it
// takes thinking or says more.
func (b *Bot) plainAsk(v visit, r request) []string {
	if name, _ := priceAsk(v, r); name == "" || r.quoted != "" || r.document != nil || r.media != nil || r.direction != "" || r.fires ||
		thought(r.text) || hasAmount(r.text) {
		return nil
	}
	return prices.Asked(r.text)
}

// hasAmount is a number that asks for a sum; the carats of gold are not one.
func hasAmount(text string) bool {
	rest := strings.NewReplacer("18", "", "24", "").Replace(format.Latin(text))
	return strings.IndexFunc(rest, unicode.IsDigit) >= 0
}

func assetName(a prices.Asset, code string) string {
	if code == "en" {
		return a.ID
	}
	persian := func(r rune) bool { return unicode.Is(unicode.Arabic, r) }
	for _, w := range a.Words {
		if strings.IndexFunc(w, persian) >= 0 {
			return w
		}
	}
	return a.Name
}

// sayPrice answers a plain price question without the model.
func (b *Bot) sayPrice(ctx context.Context, v visit, r request) bool {
	items := b.plainAsk(v, r)
	if len(items) == 0 {
		return false
	}
	code := askedLang(v, r.text)
	res, ok := b.priceAnswer(ctx, b.c.Words.Printer(code), code, items)
	if !ok {
		return false
	}
	res.Question, res.Stored = r.text, false
	b.deliver(ctx, v, r.edit, res)
	if err := b.c.Store.Count(ctx, b.today(), 1, 0, 0); err != nil {
		b.c.Log.Warn("usage", "err", err)
	}
	if err := b.record(ctx, v, r, res.Text, "market_price", "code"); err != nil {
		b.c.Log.Warn("run not recorded", "err", err)
	}
	return true
}
