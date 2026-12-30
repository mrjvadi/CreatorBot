package tools

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/mrjvadi/nilagent/internal/prices"
)

// priceTool is the only source of market prices.
const priceTool = "market_price"

func priceTools() []tool {
	ids, _ := json.Marshal(prices.IDs()) // a list of strings always marshals
	return []tool{
		{define(priceTool, "Free-market prices in Iran (toman): currency, gold, coin, crypto. Always use it for a price.",
			`{"type":"object","properties":{"items":{"type":"array","items":{"type":"string","enum":`+string(ids)+`}}},"required":["items"]}`),
			func(s *Session) bool { return s.who.Features.MarketPrice },
			(*Session).marketPrice},
	}
}

func (s *Session) marketPrice(ctx context.Context, a args) (string, error) {
	items := a.Items
	if len(items) == 0 {
		items = prices.Asked(s.who.Question)
	}
	if len(items) == 0 || len(items) > 8 {
		return "", errText("items must name 1 to 8 of: " + strings.Join(prices.IDs(), ", "))
	}
	text, dollar := prices.Report(ctx, s.box.Prices, items, s.box.Now(), s.box.Zone)
	s.mu.Lock()
	defer s.mu.Unlock()
	if dollar > 0 {
		s.dollar = dollar
	}
	// Only a price that was answered opens the other tools.
	if s.box.Prices != nil && !strings.Contains(text, "source is not answering") && !strings.Contains(text, "did not name the unit") {
		s.priceFirst = false
	}
	return text, nil
}

// marked notes official or old dollar rates in text from the web.
func (s *Session) marked(ctx context.Context, text string) string {
	if s.box.Prices == nil || !s.who.Features.MarketPrice || prices.Mark(text, 1) == text {
		return text
	}
	s.mu.Lock()
	free := s.dollar
	s.mu.Unlock()
	if free == 0 {
		p, err := s.box.Prices.Toman(ctx, "USD")
		if err != nil {
			return text
		}
		free = p.Value
		s.mu.Lock()
		s.dollar = free
		s.mu.Unlock()
	}
	return prices.Mark(text, free)
}
