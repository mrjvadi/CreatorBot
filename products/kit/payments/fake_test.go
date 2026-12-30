package payments_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

// fake is a provider the test speaks for.
type fake struct {
	info gateway.Info

	mu       sync.Mutex
	verdict  gateway.Verdict
	answers  func(o gateway.Opened) (gateway.Verdict, error)
	openErr  error
	fee      int64
	checkErr error
	opens    []gateway.Order
	checks   []gateway.Opened
	delay    time.Duration
}

func newFake(kind string) *fake {
	return &fake{info: gateway.Info{Kind: kind, Currency: "IRT", Page: 20 * time.Minute, Fields: []gateway.Field{
		{Name: "key", Secret: true, Required: true, Kind: "text"}, {Name: "sandbox", Kind: "switch"},
		{Name: "usd_rate", Kind: "number"}}}, verdict: gateway.Verdict{State: gateway.Waiting}}
}

func (f *fake) Info() gateway.Info             { return f.info }
func (f *fake) Validate(gateway.Config) error  { return nil }
func (f *fake) TestMode(c gateway.Config) bool { return c["sandbox"] == "1" }
func (f *fake) New(c gateway.Config, _ *http.Client) (gateway.Gateway, error) {
	if c["key"] == "" {
		return nil, &gateway.Refused{Code: "nokey", Setup: true}
	}
	return &fakeGateway{f: f, key: c["key"]}, nil
}

func (f *fake) say(v gateway.Verdict) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verdict = v
}

func (f *fake) counts() (opens, checks int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.opens), len(f.checks)
}

type fakeGateway struct {
	f   *fake
	key string
}

func (g *fakeGateway) Open(_ context.Context, o gateway.Order) (gateway.Page, error) {
	g.f.mu.Lock()
	defer g.f.mu.Unlock()
	if g.f.openErr != nil {
		return gateway.Page{}, g.f.openErr
	}
	g.f.opens = append(g.f.opens, o)
	n := strconv.Itoa(len(g.f.opens))
	return gateway.Page{URL: "https://pay.example/p/" + n, Reference: "ref-" + o.ID, Asked: o.Toman + g.f.fee}, nil
}

func (g *fakeGateway) Check(_ context.Context, o gateway.Opened) (gateway.Verdict, error) {
	g.f.mu.Lock()
	g.f.checks = append(g.f.checks, o)
	v, answers, delay, failed := g.f.verdict, g.f.answers, g.f.delay, g.f.checkErr
	g.f.mu.Unlock()
	time.Sleep(delay)
	if failed != nil {
		return gateway.Verdict{}, failed
	}
	if answers != nil {
		return answers(o)
	}
	return v, nil
}

// Webhook reads {"order":…,"state":…,"toman":…}; signed with the key in X-Sig.
func (g *fakeGateway) Webhook(r *http.Request, body []byte) (string, string, bool, gateway.Verdict, error) {
	var in struct {
		Order string
		Ref   string
		State gateway.State
		Toman int64
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return "", "", false, gateway.Verdict{}, err
	}
	sig := r.Header.Get("X-Sig")
	if sig != "" && sig != g.key {
		return "", "", false, gateway.Verdict{}, errors.New("bad signature")
	}
	return in.Order, in.Ref, sig == g.key, gateway.Verdict{State: in.State, Toman: in.Toman, Reference: "w-" + in.Order}, nil
}

// order is our id of the n-th page opened.
func (f *fake) order(n int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opens[n-1].ID
}

// token is our return token of the n-th page opened.
func (f *fake) token(n int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := f.opens[n-1].ReturnURL
	return u[strings.LastIndex(u, "/")+1:]
}
