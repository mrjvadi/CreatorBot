package payhttp_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mrjvadi/products/kit/payments"
	"github.com/mrjvadi/products/kit/payments/payhttp"
)

func jsonIDs(ids ...int64) string {
	raw, _ := json.Marshal(map[string][]int64{"ids": ids})
	return string(raw)
}

func TestTheCardsKeepTheOwnersOrderAndOnlyAManagerChangesIt(t *testing.T) {
	r := newRig(t)
	r.b.Save(payments.MethodInput{Kind: payments.KindCard, Enabled: true})
	first := r.b.Card("6037991234567893", 0)
	second := r.b.Card("6219861012345673", 0)

	r.must(t, "POST", "/cards/order", jsonIDs(second, first))
	cards, err := r.b.Engine.Cards(context.Background())
	if err != nil || len(cards) != 2 || cards[0].ID != second {
		t.Fatalf("order not kept: %v %+v", err, cards)
	}

	r.allow[payhttp.Manage] = false
	if code, out := r.api(t, "POST", "/cards/order", jsonIDs(first, second)); code != http.StatusForbidden {
		t.Fatalf("a viewer reordered: %d %s", code, out)
	}
}

func TestAttachingByCodeNeverReadsARowNumber(t *testing.T) {
	r := newRig(t)
	code, out := r.api(t, "POST", "/deposits/1/attach", `{"code":"1"}`)
	if code != http.StatusNotFound || !strings.Contains(out, `"not_found"`) {
		t.Fatalf("a number was taken for a code: %d %s", code, out)
	}
}
