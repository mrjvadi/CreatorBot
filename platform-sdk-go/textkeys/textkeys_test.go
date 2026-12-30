package textkeys

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fake struct {
	calls  atomic.Int32
	mu     sync.Mutex
	asked  [][]string
	values map[string]string
	unk    []string
	unav   []string
	err    error
	delay  time.Duration
}

func (f *fake) Resolve(ctx context.Context, keys []string) (Reply, error) {
	f.calls.Add(1)
	f.mu.Lock()
	f.asked = append(f.asked, append([]string(nil), keys...))
	f.mu.Unlock()
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return Reply{}, ctx.Err()
		}
	}
	if f.err != nil {
		return Reply{}, f.err
	}
	return Reply{Values: f.values, Unknown: f.unk, Unavailable: f.unav}, nil
}

func TestNoBracesNoWork(t *testing.T) {
	f := &fake{}
	c := New(f)
	if got := c.Render(context.Background(), "hello {name}"); got != "hello {name}" {
		t.Fatal(got)
	}
	if f.calls.Load() != 0 {
		t.Fatal("asked without a key")
	}
}

func TestNilClient(t *testing.T) {
	var c *Client
	if c.Render(context.Background(), "{{a.b}}") != "{{a.b}}" {
		t.Fatal("nil client must pass through")
	}
	if New(nil) != nil {
		t.Fatal("New(nil) must be nil")
	}
	if got := c.RenderAll(context.Background(), "<a>", html.EscapeString); got != "&lt;a&gt;" {
		t.Fatal(got)
	}
}

func TestRenderAndLegacy(t *testing.T) {
	f := &fake{values: map[string]string{"currency.bitcoin": "۱۲۳", "btc_usd": "99.5"}, unk: []string{"x.y"}}
	c := New(f)
	got := c.Render(context.Background(), "BTC {{currency.bitcoin}} / {{btc_usd}} / {{x.y}} / {{Bad.Key}}")
	if got != "BTC ۱۲۳ / 99.5 / {{x.y}} / {{Bad.Key}}" {
		t.Fatal(got)
	}
	if len(f.asked) != 1 || len(f.asked[0]) != 3 {
		t.Fatalf("asked %v", f.asked)
	}
}

func TestUnavailableAndErrors(t *testing.T) {
	f := &fake{err: errors.New("down")}
	c := New(f)
	if got := c.Render(context.Background(), "a {{news.latest}}"); got != "a "+Unavailable {
		t.Fatal(got)
	}
	// failure cached briefly: no second call
	c.Render(context.Background(), "{{news.latest}}")
	if f.calls.Load() != 1 {
		t.Fatalf("calls=%d", f.calls.Load())
	}
	f2 := &fake{values: map[string]string{}, unav: []string{"a.b"}}
	if got := New(f2).Render(context.Background(), "{{a.b}}"); got != Unavailable {
		t.Fatal(got)
	}
}

func TestEscaping(t *testing.T) {
	f := &fake{values: map[string]string{"a.b": "<b>&"}, unk: []string{"no.pe"}}
	c := New(f)
	if got := c.RenderEscaped(context.Background(), "<i>{{a.b}}</i>", html.EscapeString); got != "<i>&lt;b&gt;&amp;</i>" {
		t.Fatal(got)
	}
	if got := c.RenderAll(context.Background(), "1 < 2 {{a.b}} {{no.pe}}", html.EscapeString); got != "1 &lt; 2 &lt;b&gt;&amp; {{no.pe}}" {
		t.Fatal(got)
	}
}

func TestCacheAndLimits(t *testing.T) {
	f := &fake{values: map[string]string{"a.b": "1"}}
	c := New(f)
	now := time.Now()
	c.now = func() time.Time { return now }
	c.Render(context.Background(), "{{a.b}}")
	c.Render(context.Background(), "{{a.b}}")
	if f.calls.Load() != 1 {
		t.Fatal("cache miss")
	}
	now = now.Add(TTL + time.Second)
	c.Render(context.Background(), "{{a.b}}")
	if f.calls.Load() != 2 {
		t.Fatal("no refresh after ttl")
	}

	// more than 20 distinct keys: the rest stay as typed
	var sb strings.Builder
	for i := 0; i < 25; i++ {
		fmt.Fprintf(&sb, "{{k.k%d}} ", i)
	}
	f3 := &fake{values: map[string]string{}}
	for i := 0; i < 25; i++ {
		f3.values[fmt.Sprintf("k.k%d", i)] = "v"
	}
	out := New(f3).Render(context.Background(), sb.String())
	if len(f3.asked[0]) != 20 || !strings.Contains(out, "{{k.k24}}") || strings.Contains(out, "{{k.k0}}") {
		t.Fatalf("limit: %v %q", len(f3.asked[0]), out)
	}
}

func TestCacheBounded(t *testing.T) {
	f := &fake{values: map[string]string{}}
	c := New(f)
	for i := 0; i < MaxCacheKeys+100; i++ {
		k := fmt.Sprintf("s.k%d", i)
		f.values[k] = "v"
		c.Render(context.Background(), "{{"+k+"}}")
	}
	if len(c.cache) > MaxCacheKeys {
		t.Fatalf("cache %d", len(c.cache))
	}
}

func TestTimeoutNeverBlocks(t *testing.T) {
	f := &fake{delay: 5 * time.Second, values: map[string]string{"a.b": "1"}}
	c := New(f)
	start := time.Now()
	got := c.Render(context.Background(), "x {{a.b}}")
	if time.Since(start) > Timeout+500*time.Millisecond {
		t.Fatal("too slow", time.Since(start))
	}
	if got != "x "+Unavailable {
		t.Fatal(got)
	}
}

func TestSingleFlight(t *testing.T) {
	f := &fake{delay: 100 * time.Millisecond, values: map[string]string{"a.b": "1"}}
	c := New(f)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); c.Render(context.Background(), "{{a.b}}") }()
	}
	wg.Wait()
	if f.calls.Load() != 1 {
		t.Fatalf("calls=%d", f.calls.Load())
	}
}

func TestValueCleaned(t *testing.T) {
	f := &fake{values: map[string]string{"a.b": "x\x00y\x1b" + strings.Repeat("z", 800)}}
	got := New(f).Render(context.Background(), "{{a.b}}")
	if strings.ContainsAny(got, "\x00\x1b") || len([]rune(got)) != MaxValueRunes {
		t.Fatal(len([]rune(got)))
	}
}

func TestPanickingRequester(t *testing.T) {
	c := New(RequesterFunc(func(context.Context, []string) (Reply, error) { panic("boom") }))
	if got := c.Render(context.Background(), "{{a.b}}"); got != Unavailable {
		t.Fatal(got)
	}
}

func TestPlaceholderGrammar(t *testing.T) {
	for _, s := range []string{"{{a}}", "{{a.b}}", "{{a.b.c}}", "{{btc_usd}}"} {
		if !Has(s) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"{{A.b}}", "{{a.b.c.d}}", "{{ a.b }}", "{a.b}", "{{}}", "{{a..b}}"} {
		if Has(s) {
			t.Fatal(s)
		}
	}
}
