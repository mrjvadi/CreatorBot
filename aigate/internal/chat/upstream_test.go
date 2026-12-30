package chat_test

import (
	"fmt"
	"testing"
	"time"

	aiv1 "github.com/mrjvadi/platform-contracts/ai/v1"
)

func TestAFailedCallCostsTheOwnerNothing(t *testing.T) {
	for name, c := range map[string]struct {
		status int
		body   string
		lost   int64
	}{
		"refused":                   {400, `{"error":{"message":"x"}}`, 0},
		"rate limited":              {429, `{}`, 0},
		"server error":              {500, `{}`, 1},
		"cut-off body":              {200, `{"choices":[{"mess`, 1},
		"no choices":                {200, `{"error":{"code":502}}`, 1},
		"empty answer":              {200, `{"choices":[{"finish_reason":"length","message":{"content":""}}],"usage":{"prompt_tokens":9,"completion_tokens":20,"cost":0.001}}`, 1},
		"unreadable cost of a call": {200, `{"choices":[{"message":{"content":"x"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"cost":-4}}`, 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.up.Answer(c.status, c.body)
			_, err := w.ask(w.request("bot-a", "k1"))
			if reason(err) != aiv1.ReasonUpstreamError || w.charged() != 0 || w.lost() != c.lost {
				t.Fatalf("%v charged %d lost %d", err, w.charged(), w.lost())
			}
			calls := w.up.Calls()
			if _, err := w.ask(w.request("bot-a", "k1")); err == nil || w.up.Calls() != calls {
				t.Fatal("one key, one upstream call")
			}
		})
	}
}

func TestATimeoutIsBookedAtTheReservedCost(t *testing.T) {
	w := newWorld(t)
	w.attempt = 100 * time.Millisecond
	w.restart()
	release := w.up.Block()
	defer release()
	_, err := w.ask(w.request("bot-a", "k1"))
	reserved := w.query(`select reserved_cost from requests`)
	if reason(err) != aiv1.ReasonUpstreamError || w.charged() != 0 || w.up.Calls() != 1 ||
		w.query(`select cost_nusd from ledger where kind='lost'`) != reserved {
		t.Fatalf("%v calls %d", err, w.up.Calls())
	}
}

func TestAnAnswerCutOffButBilledIsCharged(t *testing.T) {
	w := newWorld(t)
	w.up.Answer(200, `{"choices":[{"error":{"code":502},"message":{"content":"half"}}],"usage":{"prompt_tokens":100,"completion_tokens":50,"cost":0.0003}}`)
	r := w.must(w.request("bot-a", "k1"))
	if r.FinishReason != "error" || r.Text != "half" || w.charged() != goodPrice {
		t.Fatalf("%+v", r)
	}
}

func TestToolCallsAreReturnedToTheCaller(t *testing.T) {
	w := newWorld(t)
	w.up.Answer(200, `{"choices":[{"finish_reason":"tool_calls","message":{"content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"stock","arguments":"{\"q\":1}"}}]}}],"usage":{"prompt_tokens":5,"completion_tokens":5,"cost":0.0003}}`)
	req := w.request("bot-a", "k1")
	req.Tools = []aiv1.Tool{{Name: "stock", Parameters: []byte(`{"type":"object"}`)}}
	r := w.must(req)
	if len(r.ToolCalls) != 1 || r.ToolCalls[0].Name != "stock" || r.ToolCalls[0].Arguments != `{"q":1}` {
		t.Fatalf("%+v", r)
	}
	if w.up.Last()["tools"] == nil {
		t.Fatal("tools not sent")
	}
}

// 100 input and 50 output tokens at the table's prices are 200000 nano-USD:
// 150000 nano-TON.
const tablePrice = 150_000

func TestAProxyIsPricedFromTheTableNeverFromItsEstimate(t *testing.T) {
	w := newWorld(t)
	w.up.Answer(200, `{"choices":[{"message":{"content":"x"}}],"usage":{"prompt_tokens":100,"completion_tokens":50,"cost":99.5}}`)
	req := w.request("bot-a", "k1")
	req.Model = "router"
	r := w.must(req)
	if r.PriceNano != tablePrice || w.query(`select cost_nusd from ledger`) != 200_000 {
		t.Fatalf("price %d", r.PriceNano)
	}
	if w.up.Last()["provider"] != nil || w.up.Last()["max_tokens"] == nil {
		t.Fatalf("%v", w.up.Last())
	}
}

func TestOpenRouterWithoutACostFieldIsPricedFromTheTable(t *testing.T) {
	w := newWorld(t)
	w.up.Answer(200, `{"choices":[{"message":{"content":"x"}}],"usage":{"prompt_tokens":100,"completion_tokens":50}}`)
	if r := w.must(w.request("bot-a", "k1")); r.PriceNano != tablePrice {
		t.Fatalf("price %d", r.PriceNano)
	}
}

func TestAnAnswerWithoutUsableUsageIsNeitherFreeNorGuessed(t *testing.T) {
	for i, usage := range []string{``, `,"usage":{}`, `,"usage":{"prompt_tokens":0,"completion_tokens":0}`,
		`,"usage":{"prompt_tokens":10}`, `,"usage":{"cost":0.5}`} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			w := newWorld(t)
			w.up.Answer(200, `{"choices":[{"message":{"content":"free-answer"}}]`+usage+`}`)
			req := w.request("bot-a", "k1")
			req.Model = "router"
			r, err := w.ask(req)
			if reason(err) != aiv1.ReasonUpstreamError || r.Text != "" || w.charged() != 0 || w.lost() != 1 {
				t.Fatalf("%+v %v", r, err)
			}
			if w.query(`select cost_nusd from ledger`) != w.query(`select reserved_cost from requests`) {
				t.Fatal("the unknown cost must count at its reserved maximum")
			}
		})
	}
}

func TestAPriceNeverExceedsWhatWasHeld(t *testing.T) {
	w := newWorld(t)
	w.up.Answer(200, `{"choices":[{"message":{"content":"x"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"cost":500}}`)
	r := w.must(w.request("bot-a", "k1"))
	if r.PriceNano != w.query(`select reserved_price from requests`) || w.query(`select cost_nusd from ledger`) != 500_000_000_000 {
		t.Fatalf("price %d", r.PriceNano)
	}
}
