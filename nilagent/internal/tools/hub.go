package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mrjvadi/nilagent/internal/baseprog"
	"github.com/mrjvadi/nilagent/internal/prices"
	"github.com/mrjvadi/nilagent/internal/settings"
)

// Hub is the data hub's services other than prices and news.
type Hub interface {
	Lookup(ctx context.Context, path string, params url.Values, ttl time.Duration) (map[string]any, error)
	Translate(ctx context.Context, text, target string) (string, string, error)
}

const (
	maxTranslate = 4000
	listCount    = 6
)

func (s *Session) hubOn(f func(settings.Features) bool) bool {
	return s.box.Hub != nil && f(s.who.Features)
}

func hubTools() []tool {
	ids, _ := json.Marshal(prices.IDs()) // a list of strings always marshals
	return []tool{
		{define("weather", "Current weather, three days of forecast and air quality of a city. Give the city's English name.",
			`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`),
			func(s *Session) bool { return s.hubOn(func(f settings.Features) bool { return f.Weather }) },
			(*Session).weather},
		{define("translate", "Translate a text into another language (target is a code like en, fa, ar, tr).",
			`{"type":"object","properties":{"text":{"type":"string"},"target":{"type":"string"}},"required":["text","target"]}`),
			func(s *Session) bool { return s.hubOn(func(f settings.Features) bool { return f.Translate }) },
			(*Session).translate},
		{define("dictionary", "Meanings, examples and pronunciation of one word; language is the word's code such as en or fa.",
			`{"type":"object","properties":{"word":{"type":"string"},"language":{"type":"string"}},"required":["word","language"]}`),
			func(s *Session) bool { return s.hubOn(func(f settings.Features) bool { return f.Dictionary }) },
			(*Session).dictionary},
		{define("movies", "Films: search by name, or what is latest or trending.",
			`{"type":"object","properties":{"kind":{"type":"string","enum":["search","latest","trending"]},"query":{"type":"string"}},"required":["kind"]}`),
			func(s *Session) bool { return s.hubOn(func(f settings.Features) bool { return f.Movies }) },
			(*Session).movies},
		{define("music", "Information about releases: search by title or artist, or the latest. It gives no audio.",
			`{"type":"object","properties":{"kind":{"type":"string","enum":["search","latest"]},"query":{"type":"string"}},"required":["kind"]}`),
			func(s *Session) bool { return s.hubOn(func(f settings.Features) bool { return f.Music }) },
			(*Session).music},
		{define("hafez", "Draw a Hafez fortune. Show the verses exactly as given, then the interpretation and source.", noParams),
			func(s *Session) bool { return s.hubOn(func(f settings.Features) bool { return f.Hafez }) },
			(*Session).hafez},
		{define("joke", "A family-safe joke. language is fa or en.", `{"type":"object","properties":{"language":{"type":"string","enum":["fa","en"]}}}`),
			func(s *Session) bool { return s.hubOn(func(f settings.Features) bool { return f.Joke }) },
			(*Session).joke},
		{define("price_chart", "A chart picture of a price; it is sent to the user with your answer.",
			`{"type":"object","properties":{"items":{"type":"array","items":{"type":"string","enum":`+string(ids)+`}}},"required":["items"]}`),
			func(s *Session) bool {
				return s.hubOn(func(f settings.Features) bool { return f.PriceChart && f.MarketPrice })
			},
			(*Session).priceChart},
	}
}

func (s *Session) lookup(ctx context.Context, path string, ttl time.Duration, pairs ...string) (map[string]any, error) {
	q := url.Values{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			q.Set(pairs[i], pairs[i+1])
		}
	}
	got, err := s.box.Hub.Lookup(ctx, path, q, ttl)
	switch {
	case errors.Is(err, baseprog.ErrMissing):
		return nil, errText("the data service has nothing for that")
	case err != nil:
		return nil, errText("the data service is not answering; do not invent the data")
	}
	return got, nil
}

// pick keeps the named fields of one object.
func pick(v any, fields ...string) map[string]any {
	in, _ := v.(map[string]any)
	out := map[string]any{}
	for _, f := range fields {
		if x, ok := in[f]; ok && x != nil && x != "" {
			if text, ok := x.(string); ok {
				x = clip(text, 300)
			}
			out[f] = x
		}
	}
	return out
}

// list picks the fields of the first items under key.
func list(body map[string]any, key string, n int, fields ...string) []map[string]any {
	items, _ := body[key].([]any)
	out := []map[string]any{}
	for _, it := range items[:min(len(items), n)] {
		out = append(out, pick(it, fields...))
	}
	return out
}

func asJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return clip(string(b), maxListRunes)
}

// found answers with a list, fenced as text of others, or says there is none.
func (s *Session) listed(from string, items []map[string]any) (string, error) {
	if len(items) == 0 {
		return "nothing was found", nil
	}
	return s.untrusted(from, asJSON(items)), nil
}

func (s *Session) weather(ctx context.Context, a args) (string, error) {
	city := strings.TrimSpace(a.City)
	if city == "" || utf8.RuneCountInString(city) > 80 {
		return "", errText("city must have 1 to 80 characters")
	}
	places, err := s.lookup(ctx, "/v1/weather/geocode", 24*time.Hour, "name", city, "count", "1", "language", "en")
	if err != nil {
		return "", err
	}
	found, _ := places["locations"].([]any)
	if len(found) == 0 {
		return "", errText("no such place; try the English name of a city")
	}
	place := pick(found[0], "name", "country", "admin1", "id")
	number, ok := place["id"].(float64)
	if !ok {
		return "", errText("no such place")
	}
	delete(place, "id")
	id := strconv.FormatInt(int64(number), 10)
	now, err := s.lookup(ctx, "/v1/weather/current", 10*time.Minute, "location_id", id)
	if err != nil {
		return "", err
	}
	out := map[string]any{"place": place, "units": now["units"], "now": now["current"]}
	if f, err := s.lookup(ctx, "/v1/weather/forecast", 30*time.Minute, "location_id", id, "days", "3"); err == nil {
		out["daily"] = f["daily"]
	}
	// Air quality is an option of the hub; without it the rest still stands.
	if air, err := s.lookup(ctx, "/v1/weather/air-quality", 30*time.Minute, "location_id", id); err == nil {
		out["air_quality"] = air["air_quality"]
	}
	return asJSON(out), nil
}

func (s *Session) translate(ctx context.Context, a args) (string, error) {
	text, target := strings.TrimSpace(a.Text), strings.ToLower(strings.TrimSpace(a.Target))
	if text == "" || utf8.RuneCountInString(text) > maxTranslate || len(target) < 2 || len(target) > 10 {
		return "", errText("give a text of at most 4000 characters and a language code")
	}
	out, from, err := s.box.Hub.Translate(ctx, text, target)
	if err != nil {
		return "", errText("the translation service is not answering; translate it yourself and say so")
	}
	return s.untrusted("translation from "+clip(from, 20), out), nil
}

func (s *Session) dictionary(ctx context.Context, a args) (string, error) {
	word := strings.TrimSpace(a.Word)
	if word == "" || utf8.RuneCountInString(word) > 60 {
		return "", errText("word must have 1 to 60 characters")
	}
	got, err := s.lookup(ctx, "/v1/dictionary/lookup", 24*time.Hour, "word", word, "language", strings.TrimSpace(a.Language))
	if err != nil {
		return "", err
	}
	return s.listed("a dictionary", list(got, "entries", listCount,
		"word", "part_of_speech", "definitions", "examples", "pronunciations", "source"))
}

func (s *Session) movies(ctx context.Context, a args) (string, error) {
	if a.Kind != "search" && a.Kind != "latest" && a.Kind != "trending" {
		return "", errText("kind must be search, latest or trending")
	}
	got, err := s.lookup(ctx, "/v1/movies/"+a.Kind, 30*time.Minute, "q", clip(a.Query, 100), "limit", strconv.Itoa(listCount))
	if err != nil {
		return "", err
	}
	return s.listed("a film database", list(got, "movies", listCount, "title", "original_title", "release_date", "overview", "vote_average", "language", "attribution"))
}

func (s *Session) music(ctx context.Context, a args) (string, error) {
	if a.Kind != "search" && a.Kind != "latest" {
		return "", errText("kind must be search or latest")
	}
	got, err := s.lookup(ctx, "/v1/music/"+a.Kind, 30*time.Minute, "query", clip(a.Query, 100), "limit", strconv.Itoa(listCount))
	if err != nil {
		return "", err
	}
	return s.listed("a music database", list(got, "releases", listCount, "title", "artist_names", "date", "country", "source"))
}

func (s *Session) hafez(ctx context.Context, _ args) (string, error) {
	got, err := s.lookup(ctx, "/v1/fortune/hafez", 0)
	if err != nil {
		return "", err
	}
	out := pick(got, "title", "verses", "source", "disclaimer")
	if in := pick(got["interpretation"], "text", "source"); len(in) > 0 {
		out["interpretation"] = in
	}
	return s.untrusted("a Hafez collection", asJSON(out)), nil
}

func (s *Session) joke(ctx context.Context, a args) (string, error) {
	lang := a.Language
	if lang != "fa" && lang != "en" {
		lang = s.who.Lang
	}
	// The hub keeps one random pick per filter for a while, so it is not cached
	// here, and it is asked for safe jokes only.
	got, err := s.lookup(ctx, "/v1/jokes/random", 0, "language", lang, "safe", "true", "count", "3")
	if err != nil {
		return "", err
	}
	return s.listed("a joke collection", list(got, "jokes", 3, "text", "setup", "delivery"))
}

func (s *Session) priceChart(ctx context.Context, a args) (string, error) {
	items := a.Items
	if len(items) == 0 {
		items = prices.Asked(s.who.Question)
	}
	if len(items) == 0 {
		return "", errText("items must name one of: " + strings.Join(prices.IDs(), ", "))
	}
	asset, ok := prices.Find(items[0])
	if !ok {
		return "", errText("no such item")
	}
	got, err := s.lookup(ctx, "/v1/chart/get", 10*time.Minute, "symbol", asset.Symbol, "lang", s.who.Lang)
	if err != nil {
		return "", err
	}
	address, _ := got["url"].(string)
	if !strings.HasPrefix(address, "http") {
		return "", errText("there is no chart for that")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.charts = []string{address}
	return "the chart of " + asset.Name + " will be sent with your answer; do not add its address", nil
}
