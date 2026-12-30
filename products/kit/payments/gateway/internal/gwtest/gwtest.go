// Package gwtest runs a driver against a stand-in provider: a test server that
// every call is sent to, whatever host the driver asks for.
package gwtest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/mrjvadi/products/kit/payments/gateway"
)

// Call is what the stand-in received.
type Call struct {
	Method, Host, Path string
	Query              url.Values
	Header             http.Header
	Body               string
}

// Form reads a form-encoded body.
func (c Call) Form() url.Values {
	v, _ := url.ParseQuery(c.Body)
	return v
}

// Reply is the stand-in's answer; Status 0 is 200.
type Reply struct {
	Status int
	Body   string
}

// Provider is a stand-in; it records the calls.
type Provider struct {
	mu     sync.Mutex
	calls  []Call
	client *http.Client
}

// New starts a stand-in that answers with f.
func New(t testing.TB, f func(Call) Reply) *Provider {
	p := &Provider{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		c := Call{Method: r.Method, Host: r.Header.Get("X-Stand-In-Host"), Path: r.URL.Path,
			Query: r.URL.Query(), Header: r.Header, Body: string(raw)}
		p.mu.Lock()
		p.calls = append(p.calls, c)
		p.mu.Unlock()
		a := f(c)
		if a.Status == 0 {
			a.Status = http.StatusOK
		}
		if a.Status >= 300 && a.Status < 400 {
			w.Header().Set("Location", "https://elsewhere.example/")
		}
		w.WriteHeader(a.Status)
		_, _ = io.WriteString(w, a.Body)
	}))
	t.Cleanup(srv.Close)
	at, _ := url.Parse(srv.URL)
	p.client = &http.Client{Transport: rewrite{at}}
	return p
}

type rewrite struct{ to *url.URL }

func (rw rewrite) RoundTrip(r *http.Request) (*http.Response, error) {
	c := r.Clone(r.Context())
	c.Header.Set("X-Stand-In-Host", r.URL.Host)
	c.URL.Scheme, c.URL.Host, c.Host = rw.to.Scheme, rw.to.Host, rw.to.Host
	return http.DefaultTransport.RoundTrip(c)
}

// Client reaches the stand-in.
func (p *Provider) Client() *http.Client { return p.client }

// Calls are the calls so far.
func (p *Provider) Calls() []Call {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Call(nil), p.calls...)
}

// Gateway makes d's gateway against the stand-in.
func (p *Provider) Gateway(t testing.TB, d gateway.Driver, c gateway.Config) gateway.Gateway {
	g, err := d.New(c, p.client)
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	return g
}

// Case is one answer to Check and what must come of it.
type Case struct {
	Name    string
	Answer  func(Call) Reply
	Change  func(*gateway.Opened)
	State   gateway.State
	Reason  string
	MoneyIn bool
	Err     bool
}

// Check runs the cases.
func Check(t *testing.T, d gateway.Driver, c gateway.Config, opened gateway.Opened, cases []Case) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			p := New(t, tc.Answer)
			o := opened
			if tc.Change != nil {
				tc.Change(&o)
			}
			v, err := p.Gateway(t, d, c).Check(context.Background(), o)
			noSecret(t, d, c, err)
			if tc.Err {
				if err == nil && v.State != gateway.Unknown {
					t.Fatalf("want an error, got %+v", v)
				}
				return
			}
			if err != nil || v.State != tc.State || v.Reason != tc.Reason || v.MoneyIn != tc.MoneyIn {
				t.Fatalf("got %+v %v, want state %d %q money %v", v, err, tc.State, tc.Reason, tc.MoneyIn)
			}
		})
	}
}

// Static answers every call the same.
func Static(status int, body string) func(Call) Reply {
	return func(Call) Reply { return Reply{Status: status, Body: body} }
}

// Faults checks what every driver must survive: a provider that is down,
// answers HTML, too much, a redirect, nonsense or a refusal of the key that
// repeats it. Nothing may come out Paid, Closed or Held, and no error may hold
// a secret.
func Faults(t *testing.T, d gateway.Driver, c gateway.Config, order gateway.Order, opened gateway.Opened) {
	t.Helper()
	echo := ""
	for _, f := range d.Info().Fields {
		if f.Secret {
			echo += " " + c[f.Name]
		}
	}
	faults := map[string]Reply{
		"server error":  {Status: 502, Body: "bad gateway"},
		"html":          {Body: "<html><body>maintenance</body></html>"},
		"html error":    {Status: 404, Body: "<html>not found</html>"},
		"huge":          {Body: `{"a":"` + strings.Repeat("x", 2<<20) + `"}`},
		"redirect":      {Status: 302},
		"empty object":  {Body: `{}`},
		"array":         {Body: `[1,2]`},
		"too many":      {Status: 429, Body: `{}`},
		"bad key":       {Status: 401, Body: `{"message":"bad key` + echo + `"}`},
		"error echoing": {Status: 400, Body: `{"status":"error","message":"no` + echo + `","errors":{"message":"` + echo + `"}}`},
	}
	for name, reply := range faults {
		t.Run("fault/"+name, func(t *testing.T) {
			p := New(t, func(Call) Reply { return reply })
			g := p.Gateway(t, d, c)
			page, err := g.Open(context.Background(), order)
			if err == nil {
				t.Fatalf("open succeeded: %+v", page)
			}
			noSecret(t, d, c, err)
			v, err := g.Check(context.Background(), opened)
			noSecret(t, d, c, err)
			if v.State == gateway.Paid || v.State == gateway.Closed || v.State == gateway.Held {
				t.Fatalf("a fault decided %+v", v)
			}
		})
	}
	t.Run("fault/down", func(t *testing.T) {
		h := &http.Client{Transport: broken{}}
		g, err := d.New(c, h)
		if err != nil {
			t.Fatal(err)
		}
		_, err = g.Open(context.Background(), order)
		if !errors.Is(err, gateway.ErrUnavailable) {
			t.Fatalf("open: %v", err)
		}
		noSecret(t, d, c, err)
		v, err := g.Check(context.Background(), opened)
		noSecret(t, d, c, err)
		if v.State == gateway.Paid || v.State == gateway.Closed || v.State == gateway.Held {
			t.Fatalf("down decided %+v", v)
		}
	})
}

type broken struct{}

func (broken) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, errors.New("dial " + r.URL.String() + " " + r.Header.Get("Authorization"))
}

func noSecret(t testing.TB, d gateway.Driver, c gateway.Config, err error) {
	t.Helper()
	if err == nil {
		return
	}
	for _, f := range d.Info().Fields {
		if f.Secret && c[f.Name] != "" && strings.Contains(err.Error(), c[f.Name]) {
			t.Fatalf("error holds %s: %v", f.Name, err)
		}
	}
}

// Secret is a stand-in credential, long enough to be masked.
const Secret = "sek-ret-0123456789" //nolint:gosec // a made-up value for the stand-ins

// Order is the order the driver tests open: 50,000 toman.
func Order() gateway.Order {
	return gateway.Order{ID: "p7-1", Toman: 50_000, Description: "order 7", UserID: 4242,
		ReturnURL: "https://bot.example/pay/r/t", WebhookURL: "https://bot.example/pay/h/x/y"}
}

// Opened is Order as stored after opening, with the provider's reference.
func Opened(reference string, named ...string) gateway.Opened {
	return gateway.Opened{Order: Order(), Reference: reference, Asked: Order().Toman, Named: named}
}

// Open opens Order against a stand-in that answers reply.
func Open(t testing.TB, d gateway.Driver, c gateway.Config, reply Reply) (gateway.Page, *Provider, error) {
	p := New(t, func(Call) Reply { return reply })
	page, err := p.Gateway(t, d, c).Open(context.Background(), Order())
	noSecret(t, d, c, err)
	return page, p, err
}

// Sent fails unless the call's body holds every part.
func Sent(t testing.TB, c Call, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(c.Body, part) {
			t.Errorf("%s %s%s: body lacks %q: %s", c.Method, c.Host, c.Path, part, c.Body)
		}
	}
}

// Refused fails unless err is a definite refusal that the owner must act on.
func Refused(t testing.TB, err error) {
	t.Helper()
	var r *gateway.Refused
	if !errors.As(err, &r) || !r.Setup {
		t.Fatalf("want a setup refusal, got %v", err)
	}
}
