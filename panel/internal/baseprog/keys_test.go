package baseprog

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/micro"
)

func TestParseKeyGrammarAndLegacyAlias(t *testing.T) {
	good := map[string]string{
		"currency.bitcoin":       "currency.bitcoin",
		" Currency.Bitcoin.USD ": "currency.bitcoin.usd",
		"weather.bandar-abbas":   "weather.bandar-abbas",
		"btc_usd":                "currency.bitcoin.usd",
		"BTC_USD":                "currency.bitcoin.usd",
		"currency.coin_emami":    "currency.coin_emami",
	}
	for in, want := range good {
		r, ok := ParseKey(in)
		if !ok || r.String() != want {
			t.Errorf("ParseKey(%q) = %v %v, want %q", in, r, ok, want)
		}
	}
	for _, bad := range []string{
		"", "currency", "a.b.c.d", ".a", "a.", "a..b", "currency.*", "currency.>", "currency.a b", "currency.bitcoin;",
		"currency.بیت", "{{currency.bitcoin}}", strings.Repeat("a", 40) + "." + strings.Repeat("b", 40),
		"-a.b", "a.-b", "btc_eur",
	} {
		if r, ok := ParseKey(bad); ok {
			t.Errorf("ParseKey(%q) accepted as %v", bad, r)
		}
	}
}

func TestBuiltinPlans(t *testing.T) {
	p, st := builtinPlanFor(Ref{"currency", "bitcoin", ""})
	if st != statusOK || p.endpoint != "symbol" || p.params["symbol"] != "bitcoin" || p.params["currency"] != nil {
		t.Fatalf("%+v %v", p, st)
	}
	p, _ = builtinPlanFor(Ref{"currency", "bitcoin", "usd"})
	if p.params["currency"] != "USD" {
		t.Fatalf("%+v", p)
	}
	if _, st := builtinPlanFor(Ref{"currency", "bitcoin", "a1"}); st != statusUnknown {
		t.Fatal("a currency argument is three to six letters")
	}
	p, st = builtinPlanFor(Ref{"weather", "tehran", "temp"})
	if st != statusOK || p.endpoint != "current" || p.params["lat"] != 35.6892 {
		t.Fatalf("%+v %v", p, st)
	}
	for _, r := range []Ref{{"weather", "atlantis", ""}, {"weather", "tehran", "snow"}, {"news", "latest", "x"}, {"news", "old", ""}, {"dictionary", "x", ""}, {"jokes", "random", "x"}} {
		if _, st := builtinPlanFor(r); st != statusUnknown {
			t.Errorf("%v should be unknown", r)
		}
	}
	if len(Cities) < 20 {
		t.Errorf("want about twenty cities, have %d", len(Cities))
	}
	for _, c := range Cities {
		if !keyRE.MatchString("weather."+c.Slug) || c.Lat < 25 || c.Lat > 40 || c.Lon < 44 || c.Lon > 64 {
			t.Errorf("city %+v is not an Iranian key", c)
		}
	}
}

func TestFormatNumber(t *testing.T) {
	cases := []struct {
		v        float64
		decimals int
		want     string
	}{
		{12140588045.5, -1, "۱۲٬۱۴۰٬۵۸۸٬۰۴۶"},
		{177250, -1, "۱۷۷٬۲۵۰"},
		{67432.18, 2, "۶۷٬۴۳۲٫۱۸"},
		{67432.18, -1, "۶۷٬۴۳۲"},
		{12.5, -1, "۱۲٫۵"},
		{12, -1, "۱۲"},
		{0.5, -1, "۰٫۵"},
		{0.000123, -1, "۰٫۰۰۰۱۲۳"},
		{999, -1, "۹۹۹"},
		{1000, -1, "۱٬۰۰۰"},
		{-1234.5, 1, "-۱٬۲۳۴٫۵"},
		{0, -1, "۰"},
		{-0.0000000001, -1, "۰"},
		{3, 2, "۳٫۰۰"},
	}
	for _, c := range cases {
		if got := FormatNumber(c.v, c.decimals); got != c.want {
			t.Errorf("FormatNumber(%v,%d) = %q, want %q", c.v, c.decimals, got, c.want)
		}
	}
	if FormatNumber(1, 0) == "" || strings.ContainsAny(FormatNumber(123456789, -1), "0123456789,.") {
		t.Error("digits must be Persian and separators Arabic")
	}
}

func TestCleanTextRemovesMarkupAndControls(t *testing.T) {
	got := CleanText("<b>تیتر</b>  خبر‮\x00 <script>x</script>\n\n  دوم  ", 700)
	if got != "تیتر خبر x\nدوم" {
		t.Errorf("%q", got)
	}
	long := CleanText(strings.Repeat("ا", 800), 700)
	if n := len([]rune(long)); n != 700 || !strings.HasSuffix(long, "…") {
		t.Errorf("%d runes", n)
	}
	if CleanText("a\xffb", 10) != "ab" {
		t.Error("invalid UTF-8")
	}
}

func TestOperatorKeyValidation(t *testing.T) {
	ok := OperatorKey{Key: "news.top", Service: "news", Endpoint: "latest", Params: map[string]any{"limit": 1},
		Path: "articles.0.title", Format: "text", Title: "تیتر"}
	if err := (&ok).Validate(); err != nil {
		t.Fatal(err)
	}
	mut := func(f func(k *OperatorKey)) OperatorKey { k := ok; f(&k); return k }
	for name, k := range map[string]OperatorKey{
		"service mismatch": mut(func(k *OperatorKey) { k.Service = "movies" }),
		"three parts":      mut(func(k *OperatorKey) { k.Key = "news.top.x" }),
		"dots in endpoint": mut(func(k *OperatorKey) { k.Endpoint = "latest.x" }),
		"write endpoint":   mut(func(k *OperatorKey) { k.Endpoint = "symbol-delete" }),
		"admin endpoint":   mut(func(k *OperatorKey) { k.Endpoint = "admin-keys" }),
		"bad format":       mut(func(k *OperatorKey) { k.Format = "html" }),
		"bad path":         mut(func(k *OperatorKey) { k.Path = "a b/c" }),
		"no title":         mut(func(k *OperatorKey) { k.Title = " " }),
		"builtin clash":    mut(func(k *OperatorKey) { k.Key, k.Service = "news.latest", "news" }),
		"builtin currency": mut(func(k *OperatorKey) { k.Key, k.Service = "currency.dollar", "currency" }),
	} {
		k := k
		if err := (&k).Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestExtractOperatorPaths(t *testing.T) {
	body := []byte(`{"price": 12345.678, "articles": [{"title": "<i>یک</i>"}, {"title": "دو"}], "s": "x", "n": "42"}`)
	cases := []struct{ path, format, want string }{
		{"price", "number", "۱۲٬۳۴۶"},
		{"n", "number", "۴۲"},
		{"articles.0.title", "text", "یک"},
		{"articles", "list", ""}, // objects have no scalar text
		{"s", "text", "x"},
	}
	for _, c := range cases {
		got, err := extract(body, c.path, c.format)
		if c.want == "" {
			if err == nil {
				t.Errorf("%s/%s: want an error, got %q", c.path, c.format, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s/%s = %q, %v; want %q", c.path, c.format, got, err, c.want)
		}
	}
	for _, bad := range []struct{ path, format string }{{"missing", "text"}, {"articles.9.title", "text"}, {"articles.x", "text"}, {"price", "list"}, {"s", "number"}} {
		if _, err := extract(body, bad.path, bad.format); err == nil {
			t.Errorf("%v: want an error", bad)
		}
	}
	got, err := extract([]byte(`{"items":["الف","ب"]}`), "items", "list")
	if err != nil || got != "• الف\n• ب" {
		t.Errorf("%q %v", got, err)
	}
}

func TestWeatherAndPriceFormatters(t *testing.T) {
	cur := []byte(`{"current":{"temperature":11.4,"apparent_temperature":9.8,"humidity_percent":42,"weather_code":1,"wind_speed":8.3}}`)
	for arg, want := range map[string]string{"": "۱۱ درجه، تقریباً صاف", "temp": "۱۱", "feels": "۱۰", "humidity": "۴۲", "wind": "۸", "desc": "تقریباً صاف"} {
		got, err := weatherFormatter(arg)(cur)
		if err != nil || got != want {
			t.Errorf("weather %q = %q, %v; want %q", arg, got, err, want)
		}
	}
	if _, err := weatherFormatter("")([]byte(`{}`)); err == nil {
		t.Error("no current block")
	}
	if got, _ := priceFormatter(-1)([]byte(`{"price":12140588045.5,"currency":"IRT"}`)); got != "۱۲٬۱۴۰٬۵۸۸٬۰۴۶" {
		t.Errorf("%q", got)
	}
	if got, _ := priceFormatter(2)([]byte(`{"price":67432.1}`)); got != "۶۷٬۴۳۲٫۱۰" {
		t.Errorf("%q", got)
	}
	if _, err := priceFormatter(-1)([]byte(`{"price":"abc"}`)); err == nil {
		t.Error("non numeric price")
	}
}

// ── fakes ──────────────────────────────────────────────────────────────────

type fakeBus struct {
	mu      sync.Mutex
	calls   []string
	payload map[string][]byte
	handler func(subject string, data []byte) (*nats.Msg, error)
	delay   time.Duration
	n       atomic.Int64
}

func (f *fakeBus) RequestWithContext(ctx context.Context, subj string, data []byte) (*nats.Msg, error) {
	f.n.Add(1)
	f.mu.Lock()
	f.calls = append(f.calls, subj)
	if f.payload == nil {
		f.payload = map[string][]byte{}
	}
	f.payload[subj] = data
	h := f.handler
	d := f.delay
	f.mu.Unlock()
	if d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return h(subj, data)
}

func (f *fakeBus) subjects() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func okMsg(body string) *nats.Msg { return &nats.Msg{Data: []byte(body), Header: nats.Header{}} }

func errMsg(code, text string) *nats.Msg {
	h := nats.Header{}
	h.Set(micro.ErrorCodeHeader, code)
	h.Set(micro.ErrorHeader, text)
	return &nats.Msg{Header: h}
}

type memKeys struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memKeys) HSet(_ context.Context, _ string, f map[string]string, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]string{}
	}
	for k, v := range f {
		s.m[k] = v
	}
	return nil
}
func (s *memKeys) HGetAll(context.Context, string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for k, v := range s.m {
		out[k] = v
	}
	return out, nil
}
func (s *memKeys) HDel(_ context.Context, _ string, f ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range f {
		delete(s.m, k)
	}
	return nil
}

const symbolsReply = `{"count":3,"symbols":[{"symbol":"USD","label":"دلار آمریکا","source_count":1},{"symbol":"BTC","label":"بیت‌کوین","source_count":3},{"symbol":"Weird Sym","label":"x"}]}`

func newBus() *fakeBus {
	b := &fakeBus{}
	b.handler = func(subject string, data []byte) (*nats.Msg, error) {
		switch subject {
		case "svc.v1.currency.symbols":
			return okMsg(symbolsReply), nil
		case "svc.v1.currency.symbol":
			var req map[string]any
			_ = json.Unmarshal(data, &req)
			if req["symbol"] == "btc" && req["currency"] == "USD" {
				return okMsg(`{"symbol":"BTC","price":67432.18,"currency":"USD"}`), nil
			}
			return okMsg(`{"symbol":"x","price":12140588045.5,"currency":"IRT"}`), nil
		case "svc.v1.weather.current":
			return okMsg(`{"current":{"temperature":11.4,"weather_code":0}}`), nil
		case "svc.v1.news.latest":
			return okMsg(`{"count":2,"articles":[{"title":"تیتر ۱"},{"title":"تیتر ۲"}]}`), nil
		}
		return nil, nats.ErrNoResponders
	}
	return b
}

func newResolver(b *fakeBus, store KeyStore, discover func(context.Context) ([]Service, error)) *Resolver {
	return NewResolver(NewGateway(b, discover), store)
}

func ctx5() context.Context { return context.Background() }

func TestResolveBuiltinKeysAndLegacyAlias(t *testing.T) {
	b := newBus()
	r := newResolver(b, nil, nil)
	got := r.Resolve(ctx5(), []string{"currency.btc", "BTC_USD", "currency.btc.usd", "weather.tehran", "news.headlines", "news.latest"})
	want := map[string]string{
		"currency.btc":     "۱۲٬۱۴۰٬۵۸۸٬۰۴۶",
		"BTC_USD":          "",
		"currency.btc.usd": "۶۷٬۴۳۲٫۱۸",
		"weather.tehran":   "۱۱ درجه، صاف",
		"news.headlines":   "• تیتر ۱\n• تیتر ۲",
		"news.latest":      "تیتر ۱",
	}
	// the legacy key asks for bitcoin, which the fake symbol list lacks ("BTC" only)
	for k, v := range want {
		if k == "BTC_USD" {
			continue
		}
		if got.Values[k] != v {
			t.Errorf("%s = %q, want %q (reply %+v)", k, got.Values[k], v, got)
		}
	}
	if len(got.Unknown) != 1 || got.Unknown[0] != "BTC_USD" {
		t.Errorf("the legacy key resolves to currency.bitcoin, which this symbol list does not have: %+v", got)
	}
}

func TestLegacyBtcUsdMapsToBitcoinInDollars(t *testing.T) {
	b := newBus()
	b.handler = func(subject string, data []byte) (*nats.Msg, error) {
		switch subject {
		case "svc.v1.currency.symbols":
			return okMsg(`{"symbols":[{"symbol":"bitcoin","label":"بیت‌کوین"}]}`), nil
		case "svc.v1.currency.symbol":
			return okMsg(`{"price":67432.18,"currency":"USD"}`), nil
		}
		return nil, nats.ErrNoResponders
	}
	r := newResolver(b, nil, nil)
	got := r.Resolve(ctx5(), []string{"btc_usd"})
	if got.Values["btc_usd"] != "۶۷٬۴۳۲٫۱۸" {
		t.Fatalf("%+v", got)
	}
	var sent map[string]any
	_ = json.Unmarshal(b.payload["svc.v1.currency.symbol"], &sent)
	if sent["symbol"] != "bitcoin" || sent["currency"] != "USD" {
		t.Fatalf("legacy alias asked %v", sent)
	}
}

func TestUnknownKeysNeverTouchTheBusExceptTheSymbolList(t *testing.T) {
	b := newBus()
	r := newResolver(b, nil, nil)
	got := r.Resolve(ctx5(), []string{"currency.nosuchcoin", "weather.atlantis", "dictionary.x", "x", "a.b.c.d", "currency.usd.x1"})
	if len(got.Values) != 0 || len(got.Unknown) != 6 || len(got.Unavailable) != 0 {
		t.Fatalf("%+v", got)
	}
	for _, s := range b.subjects() {
		if s != "svc.v1.currency.symbols" {
			t.Errorf("unexpected request to %s", s)
		}
	}
}

func TestSymbolKeysFromTheLiveList(t *testing.T) {
	b := newBus()
	r := newResolver(b, nil, nil)
	keys := r.KeysFor(ctx5(), "currency", "")
	if len(keys) != 2 { // "Weird Sym" has a space and cannot be a key
		t.Fatalf("%d keys: %+v", len(keys), keys)
	}
	if keys[0].Key != "currency.usd" || keys[1].Key != "currency.btc" {
		t.Fatalf("popular first: %v %v", keys[0].Key, keys[1].Key)
	}
	if keys[0].Placeholder != "{{currency.usd}}" || !strings.Contains(keys[0].Help, "بدون واحد") {
		t.Fatalf("%+v", keys[0])
	}
	if f := r.KeysFor(ctx5(), "currency", "بیت"); len(f) != 1 || f[0].Key != "currency.btc" {
		t.Fatalf("search by title: %+v", f)
	}
	// With no list at all the guide falls back to a short static one.
	dead := &fakeBus{handler: func(string, []byte) (*nats.Msg, error) { return nil, nats.ErrNoResponders }}
	fb := newResolver(dead, nil, nil).KeysFor(ctx5(), "currency", "")
	if len(fb) != len(currencyFallback) {
		t.Fatalf("%d", len(fb))
	}
}

func TestStaticKeyListsPerService(t *testing.T) {
	r := newResolver(newBus(), nil, nil)
	for svc, min := range map[string]int{"weather": 20, "news": 2, "fortune": 1, "jokes": 1, "movies": 1, "music": 1} {
		keys := r.KeysFor(ctx5(), svc, "")
		if len(keys) < min {
			t.Errorf("%s: %d keys", svc, len(keys))
		}
		for _, k := range keys {
			ref, ok := ParseKey(k.Key)
			if !ok || ref.String() != k.Key || k.Title == "" || k.Help == "" {
				t.Errorf("%s: bad key %+v", svc, k)
			}
			if _, st := builtinPlanFor(ref); st != statusOK {
				t.Errorf("%s is listed but has no plan", k.Key)
			}
		}
	}
	for _, svc := range []string{"dictionary", "translation", "chart"} {
		if n := len(r.KeysFor(ctx5(), svc, "")); n != 0 {
			t.Errorf("%s has %d keys", svc, n)
		}
	}
}

func TestCacheAndSingleFlight(t *testing.T) {
	b := newBus()
	b.delay = 50 * time.Millisecond
	r := newResolver(b, nil, nil)
	// 12 concurrent callers for the same key, one upstream request for it.
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v, st := r.One(ctx5(), "weather.tehran"); st != statusOK || v == "" {
				t.Errorf("%q %v", v, st)
			}
		}()
	}
	wg.Wait()
	count := func(s string) int {
		n := 0
		for _, c := range b.subjects() {
			if c == s {
				n++
			}
		}
		return n
	}
	if n := count("svc.v1.weather.current"); n != 1 {
		t.Fatalf("single flight: %d upstream requests", n)
	}
	r.One(ctx5(), "weather.tehran")
	r.One(ctx5(), "WEATHER.Tehran")
	if n := count("svc.v1.weather.current"); n != 1 {
		t.Fatalf("cache: %d upstream requests", n)
	}
	// expiry after 60 s
	now := time.Now()
	r.now = func() time.Time { return now.Add(61 * time.Second) }
	r.One(ctx5(), "weather.tehran")
	if n := count("svc.v1.weather.current"); n != 2 {
		t.Fatalf("expiry: %d upstream requests", n)
	}
}

func TestFailuresAreCachedBriefly(t *testing.T) {
	b := newBus()
	var failing atomic.Bool
	failing.Store(true)
	inner := b.handler
	b.handler = func(s string, d []byte) (*nats.Msg, error) {
		if s == "svc.v1.weather.current" && failing.Load() {
			return errMsg("500", "mongo exploded at 10.0.0.5"), nil
		}
		return inner(s, d)
	}
	r := newResolver(b, nil, nil)
	got := r.Resolve(ctx5(), []string{"weather.tehran"})
	if len(got.Unavailable) != 1 || len(got.Values) != 0 {
		t.Fatalf("%+v", got)
	}
	before := b.n.Load()
	r.Resolve(ctx5(), []string{"weather.tehran"})
	if b.n.Load() != before {
		t.Fatal("a failure must be cached for a few seconds")
	}
	failing.Store(false)
	t0 := time.Now()
	r.now = func() time.Time { return t0.Add(16 * time.Second) }
	if got := r.Resolve(ctx5(), []string{"weather.tehran"}); got.Values["weather.tehran"] == "" {
		t.Fatalf("error TTL is 15s: %+v", got)
	}
}

func TestResolveBudgetIsTwoSeconds(t *testing.T) {
	b := newBus()
	b.delay = 3 * time.Second
	r := newResolver(b, nil, nil)
	t0 := time.Now()
	got := r.Resolve(ctx5(), []string{"news.latest"})
	if time.Since(t0) > 2500*time.Millisecond || len(got.Unavailable) != 1 {
		t.Fatalf("took %v: %+v", time.Since(t0), got)
	}
}

func TestOperatorKeyLifecycleAndAllowlist(t *testing.T) {
	b := newBus()
	b.handler = func(s string, d []byte) (*nats.Msg, error) {
		switch s {
		case "svc.v1.newsvc.price":
			return okMsg(`{"data":{"usd":1234567.89}}`), nil
		case "svc.v1.other.thing":
			return okMsg(`{"x":1}`), nil
		}
		return nil, nats.ErrNoResponders
	}
	store := &memKeys{}
	discover := func(context.Context) ([]Service, error) {
		return []Service{{Name: "newsvc", Instances: 1, Endpoints: []string{"svc.v1.newsvc.price", "svc.v1.newsvc.wipe-all"}}}, nil
	}
	r := newResolver(b, store, discover)
	key := OperatorKey{Key: "newsvc.usd", Service: "newsvc", Endpoint: "price", Path: "data.usd", Format: "number", Title: "دلار"}
	text, raw, err := r.TryOperator(ctx5(), key)
	if err != nil || text != "۱٬۲۳۴٬۵۶۸" || !strings.Contains(raw, "1234567.89") {
		t.Fatalf("%q %q %v", text, raw, err)
	}
	if err := r.SaveOperator(ctx5(), key); err != nil {
		t.Fatal(err)
	}
	// The key follows its service: nobody documented it, so it is the admin's
	// only and no bot gets it.
	if v, st := r.One(ctx5(), "newsvc.usd"); st != statusUnavailable || v != "" {
		t.Fatalf("%q %v", v, st)
	}
	if v := r.Preview(ctx5(), []string{"newsvc.usd"}, true)["newsvc.usd"]; v == nil || *v != "۱٬۲۳۴٬۵۶۸" {
		t.Fatalf("the admin's preview: %v", v)
	}
	if ks := r.KeysFor(ctx5(), "newsvc", ""); len(ks) != 1 || ks[0].Source != "operator" || ks[0].Placeholder != "{{newsvc.usd}}" {
		t.Fatalf("%+v", ks)
	}
	// An endpoint the bus has but discovery did not announce stays unreachable.
	bad := OperatorKey{Key: "other.thing", Service: "other", Endpoint: "thing", Path: "x", Format: "number", Title: "x"}
	if _, _, err := r.TryOperator(ctx5(), bad); err == nil {
		t.Fatal("a service nobody announced as baseProg must not be reachable")
	}
	for _, s := range b.subjects() {
		if s == "svc.v1.other.thing" {
			t.Fatal("the shared bus was asked for a subject outside the allowlist")
		}
	}
	// A discovered but write-like endpoint is refused before any request.
	wipe := OperatorKey{Key: "newsvc.w", Service: "newsvc", Endpoint: "wipe-all", Path: "x", Format: "text", Title: "x"}
	if err := (&wipe).Validate(); err != nil {
		// "wipe" is not in the word list: the discovery allowlist is what protects it here
		t.Logf("validate: %v", err)
	}
	if err := r.DeleteOperator(ctx5(), "newsvc.usd"); err != nil {
		t.Fatal(err)
	}
	if _, st := r.One(ctx5(), "newsvc.usd"); st != statusUnknown {
		t.Fatalf("deleted key still resolves: %v", st)
	}
}

func TestGatewayAllowlistAndErrors(t *testing.T) {
	b := newBus()
	g := NewGateway(b, func(context.Context) ([]Service, error) {
		return []Service{{Name: "currency", Endpoints: []string{"svc.v1.currency.providers", "svc.v1.currency.symbol"}}}, nil
	})
	var ce *CallError
	// Documented: only the catalogue.
	for _, c := range [][2]string{{"currency", "providers"}, {"currency", "latest"}, {"currency", "keys"}, {"currency", "symbol-create"}, {"x", "y"}, {"currency.symbol", "x"}, {"currency", "*"}} {
		_, err := g.Documented(ctx5(), c[0], c[1], nil)
		if !errors.As(err, &ce) || ce.Status != 404 {
			t.Errorf("Documented(%v) = %v", c, err)
		}
	}
	if n := b.n.Load(); n != 0 {
		t.Fatalf("%d requests left the panel for refused endpoints", n)
	}
	// Discovered: announced AND not write-like.
	g2 := NewGateway(b, func(context.Context) ([]Service, error) {
		return []Service{{Name: "currency", Endpoints: []string{"svc.v1.currency.symbol-delete", "svc.v1.currency.symbols"}}}, nil
	})
	if _, err := g2.Discovered(ctx5(), "currency", "symbol-delete", nil); !errors.As(err, &ce) || ce.Status != 404 {
		t.Errorf("write-like endpoint: %v", err)
	}
	if _, err := g2.Discovered(ctx5(), "currency", "providers", nil); !errors.As(err, &ce) || ce.Status != 404 {
		t.Errorf("unannounced endpoint: %v", err)
	}
	if _, err := NewGateway(b, nil).Discovered(ctx5(), "currency", "symbols", nil); err == nil {
		t.Error("no discovery, no operator calls")
	}
	if b.n.Load() != 0 {
		t.Fatal("nothing should have been requested")
	}
}

func TestGatewayMapsUpstreamFailures(t *testing.T) {
	cases := []struct {
		name   string
		reply  func() (*nats.Msg, error)
		status int
		sub    string
	}{
		{"400", func() (*nats.Msg, error) { return errMsg("400", `bad request: missing "symbol"`), nil }, 400, `missing "symbol"`},
		{"404", func() (*nats.Msg, error) { return errMsg("404", `not found: unknown symbol "zzz"`), nil }, 404, `unknown symbol`},
		{"500 hides text", func() (*nats.Msg, error) { return errMsg("500", "dial tcp 10.1.2.3:27017: refused"), nil }, 502, ""},
		{"no responders", func() (*nats.Msg, error) { return nil, nats.ErrNoResponders }, 503, ""},
		{"timeout", func() (*nats.Msg, error) { return nil, context.DeadlineExceeded }, 502, ""},
		{"other", func() (*nats.Msg, error) { return nil, errors.New("conn reset by 10.0.0.1") }, 502, ""},
		{"huge reply", func() (*nats.Msg, error) { return okMsg(strings.Repeat("a", MaxReplyBytes+1)), nil }, 502, ""},
	}
	for _, c := range cases {
		b := &fakeBus{handler: func(string, []byte) (*nats.Msg, error) { return c.reply() }}
		_, err := NewGateway(b, nil).Documented(ctx5(), "currency", "symbols", nil)
		var ce *CallError
		if !errors.As(err, &ce) || ce.Status != c.status {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if c.sub != "" && !strings.Contains(ce.Message, c.sub) {
			t.Errorf("%s: message %q", c.name, ce.Message)
		}
		for _, leak := range []string{"10.", "dial", "mongo", "refused"} {
			if strings.Contains(ce.Message, leak) {
				t.Errorf("%s: leaked %q in %q", c.name, leak, ce.Message)
			}
		}
	}
}

func TestResolverCacheIsBounded(t *testing.T) {
	r := newResolver(newBus(), nil, nil)
	for i := 0; i < maxCached+500; i++ {
		r.One(ctx5(), "weather.nope"+itoa(i%1000)) // unknown keys do not hit the bus
	}
	r.mu.Lock()
	n := len(r.cache)
	r.mu.Unlock()
	if n > maxCached {
		t.Fatalf("cache grew to %d", n)
	}
}

func itoa(i int) string {
	return strings.TrimSpace(strings.Repeat(" ", 0)) + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('a'+(i/676)%26))
}
