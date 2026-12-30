package prices

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/nilagent/internal/baseprog"
)

func TestAPriceQuestionNamesItsAssets(t *testing.T) {
	for text, want := range map[string][]string{
		"قیمت دلار": {"dollar"}, "دلار چنده؟": {"dollar"}, "نیم‌سکه چند؟": {"coin_half"},
		"قیمت بیت‌کوین و تتر": {"tether", "bitcoin"}, "what is the price of gold": {"gold18"}, "how much is 1 euro": {"euro"},
		"دلار و طلا دو دارایی‌اند": nil, "flip a coin": nil, "قیمت گوشی": nil, "تاریخ دلار را بگو": nil,
	} {
		if got := Asked(text); !slices.Equal(got, want) {
			t.Errorf("Asked(%q) = %v, want %v", text, got, want)
		}
	}
}

// hub answers like baseProg; unit is what it says the figure is in.
func hub(t *testing.T, unit string, usd string) Source {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "k-baseprog" || r.URL.Query().Get("currency") != "IRT" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		price := usd
		if r.URL.Query().Get("symbol") == "tether" {
			price = "98000"
		}
		_, _ = w.Write([]byte(`{"price":` + price + `,"currency":"` + unit + `","updated_at":"2026-12-25 10:00:00"}`))
	}))
	t.Cleanup(srv.Close)
	return baseprog.New(srv.URL, "k-baseprog", time.UTC)
}

func TestThePriceIsShownInTomanWhateverUnitTheHubNames(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 5, 0, 0, time.UTC)
	for _, c := range []struct{ unit, raw string }{{"IRT", "99000"}, {"IRR", "990000"}} {
		text, dollar := Report(context.Background(), hub(t, c.unit, c.raw), []string{"dollar"}, now, time.UTC)
		if dollar != 99000 || !strings.Contains(text, "99,000 toman") || strings.Contains(text, "older than") {
			t.Error(c.unit, dollar, text)
		}
	}
	text, dollar := Report(context.Background(), hub(t, "", "99000"), []string{"dollar"}, now, time.UTC)
	if dollar != 0 || !strings.Contains(text, "did not name the unit") {
		t.Error("an unnamed unit must be refused:", text)
	}
	text, _ = Report(context.Background(), hub(t, "IRT", "99000"), []string{"dollar"}, now.Add(time.Hour), time.UTC)
	if !strings.Contains(text, "older than 15 minutes") {
		t.Error(text)
	}
}

// The hub's mean counts sources that stopped; its time is the oldest one's.
func TestAStoppedSourceDoesNotMoveThePriceOrItsTime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"price":500,"median":900,"sample_size":4,"currency":"IRT","updated_at":"2026-11-03 12:55:40"}`))
	}))
	defer srv.Close()
	text, _ := Report(context.Background(), baseprog.New(srv.URL, "k", time.UTC), []string{"bitcoin"}, time.Now(), time.UTC)
	if !strings.Contains(text, "900 toman") || strings.Contains(text, "2026-11-03") || !strings.Contains(text, "4 sources") {
		t.Error(text)
	}
}

func TestWithoutTheSourceNothingIsGuessed(t *testing.T) {
	text, dollar := Report(context.Background(), nil, []string{"dollar"}, time.Now(), time.UTC)
	if dollar != 0 || !strings.Contains(text, "not connected") {
		t.Error(text)
	}
	down := baseprog.New("http://127.0.0.1:1", "k-baseprog", time.UTC)
	text, dollar = Report(context.Background(), down, []string{"dollar"}, time.Now(), time.UTC)
	if dollar != 0 || !strings.Contains(text, "not answering") || strings.Contains(text, "127.0.0.1") {
		t.Error(text)
	}
}

func TestAnOfficialRateOnAPageIsMarked(t *testing.T) {
	got := Mark("دلار رسمی: ۴۲۰۰۰ ریال\nدلار آزاد امروز ۹۹,۵۰۰ تومان\nUSD 285,000 rial official\nسال ۱۴۰۵ دلار", 99000)
	lines := strings.Split(got, "\n")
	if !strings.Contains(lines[0], "official or old") || strings.Contains(lines[1], "official or") ||
		!strings.Contains(lines[2], "official or old") || strings.Contains(lines[3], "[") {
		t.Error(got)
	}
}
