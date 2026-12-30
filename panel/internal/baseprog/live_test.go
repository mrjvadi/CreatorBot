package baseprog

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

// Replies below are trimmed copies of what the live baseProg answered.

const (
	liveBitcoin = `{"currency":"USD","deviation":9586.24,"label":"بیت‌کوین","max":72750.37,"median":47182.18,"min":46525.6,"price":51351.57,"sample_size":6,"symbol":"bitcoin","updated_at":"2026-11-03 12:53:39"}`
	liveUSD     = `{"currency":"IRT","deviation":10450,"label":"دلار","max":298831,"median":294714,"min":273053,"price":291000,"sample_size":4,"symbol":"usd","updated_at":"2026-12-10 00:00:00"}`
	liveEmami   = `{"currency":"IRT","deviation":0,"label":"سکه امامی","max":263320000,"median":263320000,"min":263320000,"price":263320000,"sample_size":1,"symbol":"coin_emami","updated_at":"2026-12-10 00:00:00"}`
	liveWeather = `{"current":{"time":"2026-12-11T09:45:00+03:30","temperature":0.1,"apparent_temperature":-3.2,"humidity_percent":54,"is_day":true,"precipitation":0,"weather_code":0,"weather_text":"clear sky","wind_speed":1.1,"wind_direction":108},"timezone":"Asia/Tehran"}`
	liveFortune = `{"id":"ganjoor-2390","title":"غزل شمارهٔ ۲۶۱","verses":["درآ که در دلِ خسته، توان درآید باز","بیا که در تنِ مُرده، رَوان درآید باز"],"source":"ganjoor"}`
	liveJoke    = `{"count":1,"jokes":[{"setup":"Why is 6 afraid of 7 in hexadecimal Canada?","delivery":"Because 7 8 9 A?","language":"en","safe":true}]}`
	liveMusic   = `{"count":1,"releases":[{"id":"f74cff78","title":"The Meeting","artist_names":"AMG","date":"2026-12-11"}]}`
)

func liveSymbols(n int) string {
	var b strings.Builder
	b.WriteString(`{"count":` + fmt.Sprint(n+4) + `,"symbols":[`)
	b.WriteString(`{"symbol":"bitcoin","label":"بیت‌کوین","labels":["Bitcoin","بیت‌کوین"],"source_count":3},`)
	b.WriteString(`{"symbol":"tether","label":"tether","labels":["Tether"],"source_count":2},`)
	b.WriteString(`{"symbol":"usd","label":"دلار","source_count":1},`)
	b.WriteString(`{"symbol":"tron","label":"tron","labels":["TRON"],"source_count":1}`)
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, `,{"symbol":"token-%d","label":"token-%d","labels":["Token %d"],"source_count":1}`, i, i, i)
	}
	b.WriteString(`]}`)
	return b.String()
}

func busWith(replies map[string]string) *fakeBus {
	b := &fakeBus{}
	b.handler = func(subject string, data []byte) (*nats.Msg, error) {
		if r, ok := replies[subject]; ok {
			return okMsg(r), nil
		}
		return nil, nats.ErrNoResponders
	}
	return b
}

func TestKeyValueUsesMedianWhenThreeOrMoreSources(t *testing.T) {
	// 6 sources: the median (47182), not the mean polluted by a dead source (51351).
	got, err := priceFormatter(2)([]byte(liveBitcoin))
	if err != nil || got != "۴۷٬۱۸۲٫۱۸" {
		t.Fatalf("%q %v", got, err)
	}
	if got, _ := priceFormatter(-1)([]byte(liveUSD)); got != "۲۹۴٬۷۱۴" {
		t.Fatalf("median of 4 sources: %q", got)
	}
	if got, _ := priceFormatter(-1)([]byte(liveEmami)); got != "۲۶۳٬۳۲۰٬۰۰۰" {
		t.Fatalf("one source uses price: %q", got)
	}
	if got, _ := priceFormatter(-1)([]byte(`{"price":100,"median":0,"sample_size":5}`)); got != "۱۰۰" {
		t.Fatalf("a zero median is no median: %q", got)
	}
	if got, _ := priceFormatter(-1)([]byte(`{"price":100,"median":50,"sample_size":2}`)); got != "۱۰۰" {
		t.Fatalf("two sources use price: %q", got)
	}
}

func TestSymbolTitlesAndPopularOrder(t *testing.T) {
	r := newResolver(busWith(map[string]string{"svc.v1.currency.symbols": liveSymbols(50)}), nil, nil)
	keys := r.KeysFor(context.Background(), "currency", "")
	if len(keys) != 54 {
		t.Fatalf("%d keys", len(keys))
	}
	want := []struct{ key, title string }{
		{"currency.usd", "قیمت دلار (تومان)"},
		{"currency.tether", "قیمت تتر (تومان)"}, // label == slug: labels[0] is English, popular Persian wins
		{"currency.bitcoin", "قیمت بیت‌کوین (تومان)"},
		{"currency.tron", "قیمت ترون (تومان)"},
		{"currency.token-0", "قیمت Token 0 (تومان)"}, // not popular: labels[0]
	}
	for i, w := range want {
		if keys[i].Key != w.key || keys[i].Title != w.title {
			t.Errorf("%d: %q %q, want %q %q", i, keys[i].Key, keys[i].Title, w.key, w.title)
		}
	}
	if symbolLabel("x", "x", []string{"X Coin"}) != "X Coin" || symbolLabel("x", "x", nil) != "x" || symbolLabel("gbp", "gbp", []string{"Pound"}) != "پوند انگلیس" {
		t.Error("symbolLabel")
	}
}

func TestLargeSymbolListIsBuiltOnce(t *testing.T) {
	b := busWith(map[string]string{"svc.v1.currency.symbols": liveSymbols(7450)})
	r := newResolver(b, nil, nil)
	ctx := context.Background()
	if n := r.KeyCount(ctx, "currency"); n != 7454 {
		t.Fatalf("%d", n)
	}
	first := r.currencyKeyList(ctx)
	t0 := time.Now()
	for i := 0; i < 200; i++ {
		r.KeysFor(ctx, "currency", "token-74")
		r.KeyCount(ctx, "currency")
	}
	if time.Since(t0) > 3*time.Second {
		t.Fatalf("200 searches over 7.5k keys took %v", time.Since(t0))
	}
	if r.currencyKeyList(ctx) != first {
		t.Fatal("the list was rebuilt")
	}
	if n := len(b.subjects()); n != 1 {
		t.Fatalf("symbols were fetched %d times", n)
	}
	if got := r.KeysFor(ctx, "currency", "token-7449"); len(got) != 1 {
		t.Fatalf("search: %d", len(got))
	}
	// Every symbol resolves in O(1) as a key, with or without a currency argument.
	if ok, _ := r.symbolKnown(ctx, "token-7000"); !ok {
		t.Fatal("known symbol")
	}
}

func TestNewsKeysPreferPersianTitles(t *testing.T) {
	mk := func(titles ...string) string {
		var a []map[string]string
		for _, t := range titles {
			a = append(a, map[string]string{"title": t, "language": "fa"})
		}
		b, _ := json.Marshal(map[string]any{"count": len(a), "articles": a})
		return string(b)
	}
	got, _ := newsTitles(1)([]byte(mk("English one", "خبر فارسی اول", "خبر دوم")))
	if got != "خبر فارسی اول" {
		t.Fatalf("%q", got)
	}
	got, _ = newsTitles(5)([]byte(mk("A", "ب خبر", "B", "ج خبر")))
	if got != "• ب خبر\n• ج خبر" {
		t.Fatalf("%q", got)
	}
	got, _ = newsTitles(2)([]byte(mk("Newest", "Older", "Oldest")))
	if got != "• Newest\n• Older" {
		t.Fatalf("no Persian title: newest first: %q", got)
	}
	if _, err := newsTitles(1)([]byte(`{"articles":[]}`)); err == nil {
		t.Fatal("no articles")
	}
	p, _ := builtinPlanFor(Ref{"news", "headlines", ""})
	if p.params["limit"] != newsWindow {
		t.Fatalf("%v", p.params)
	}
}

func TestBuiltinKeysAgainstLiveReplies(t *testing.T) {
	b := &fakeBus{}
	var jokeCalls []string
	b.handler = func(subject string, data []byte) (*nats.Msg, error) {
		switch subject {
		case "svc.v1.currency.symbols":
			return okMsg(liveSymbols(0)), nil
		case "svc.v1.currency.symbol":
			return okMsg(liveBitcoin), nil
		case "svc.v1.weather.current":
			return okMsg(liveWeather), nil
		case "svc.v1.fortune.hafez":
			return okMsg(liveFortune), nil
		case "svc.v1.jokes.random":
			jokeCalls = append(jokeCalls, string(data))
			if strings.Contains(string(data), `"fa"`) {
				return okMsg(`{"count":0,"jokes":null}`), nil
			}
			return okMsg(liveJoke), nil
		case "svc.v1.movies.trending", "svc.v1.movies.upcoming":
			return okMsg(`{"count":0,"movies":null}`), nil
		case "svc.v1.music.latest":
			return okMsg(liveMusic), nil
		}
		return nil, nats.ErrNoResponders
	}
	r := newResolver(b, nil, nil)
	got := r.Resolve(context.Background(), []string{"currency.bitcoin.usd", "weather.tehran", "weather.tehran.desc", "fortune.hafez", "jokes.random", "movies.trending", "movies.upcoming", "music.latest", "translation.x"})
	exp := map[string]string{
		"currency.bitcoin.usd": "۴۷٬۱۸۲٫۱۸",
		"weather.tehran":       "۰ درجه، صاف",
		"weather.tehran.desc":  "صاف",
		"fortune.hafez":        "درآ که در دلِ خسته، توان درآید باز\nبیا که در تنِ مُرده، رَوان درآید باز",
		"jokes.random":         "Why is 6 afraid of 7 in hexadecimal Canada?\nBecause 7 8 9 A?",
		"music.latest":         "• AMG — The Meeting",
	}
	for k, v := range exp {
		if got.Values[k] != v {
			t.Errorf("%s = %q, want %q", k, got.Values[k], v)
		}
	}
	if len(got.Unavailable) != 2 || got.Unavailable[0] != "movies.trending" || got.Unavailable[1] != "movies.upcoming" {
		t.Errorf("empty movie lists are unavailable, not errors: %+v", got)
	}
	if len(got.Unknown) != 1 || got.Unknown[0] != "translation.x" {
		t.Errorf("%+v", got)
	}
	if len(jokeCalls) != 2 || !strings.Contains(jokeCalls[0], `"language":"fa"`) || strings.Contains(jokeCalls[1], "language") {
		t.Errorf("jokes should ask fa first, then anything: %v", jokeCalls)
	}
}

func TestCleanTextDecodesEntities(t *testing.T) {
	if got := CleanText("A &amp; B&nbsp;&nbsp;C &lt;b&gt;x&lt;/b&gt;", 100); got != "A & B C x" {
		t.Fatalf("%q", got)
	}
}
