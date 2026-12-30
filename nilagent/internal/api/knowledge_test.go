package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/nilagent/internal/bank"
	"github.com/mrjvadi/nilagent/internal/profile"
)

func TestKnowledgeIsListedCorrectedLockedAndDeleted(t *testing.T) {
	w := newWorld(t)
	id, err := w.store.SaveEntry(context.Background(), bank.Entry{Kind: "claim", Verdict: bank.False, Question: "the bridge fell",
		Key: "the bridge fell", Answer: "It stands.", Lang: "en", LearnedAt: w.now, CheckedAt: w.now, ExpiresAt: w.now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/knowledge/" + strconv.FormatInt(id, 10)
	if _, got, raw := w.do("GET", "/api/knowledge?q=BRIDGE&kind=claim&age=fresh", ""); got["total"] != float64(1) || !strings.Contains(raw, `"today"`) || !strings.Contains(raw, `"sources":[]`) {
		t.Fatal(raw)
	}
	if _, got, _ := w.do("GET", "/api/knowledge?age=stale", ""); got["total"] != float64(0) {
		t.Error("fresh listed as stale")
	}
	for body, field := range map[string]string{`{"verdict":"maybe"}`: "verdict", `{"answer":""}`: "answer",
		`{"keywords":["a","b","c","d","e","f","g","h","i","j","k","l","m"]}`: "keywords"} {
		if code, got, _ := w.do("PUT", path, body); code != http.StatusUnprocessableEntity || got["field"] != field {
			t.Error(body, code, got)
		}
	}
	code, got, raw := w.do("PUT", path, `{"answer":"Corrected by hand.","verdict":"true","locked":true}`)
	if code != http.StatusOK || got["locked"] != true || got["verdict"] != "true" || !strings.Contains(raw, `"history":[{"answer":"It stands.","verdict":"false"`) {
		t.Fatal(code, raw)
	}
	if code, _, raw := w.do("PUT", path, `{"topic":"Old Bridge","keywords":["Bridge","bridge","City"]}`); code != http.StatusOK ||
		!strings.Contains(raw, `"topic":"Old Bridge"`) || !strings.Contains(raw, `"keywords":["bridge","city"]`) {
		t.Error(code, raw)
	}
	if code, _, raw := w.do("POST", path+"/refresh", ""); code != http.StatusBadGateway || !strings.Contains(raw, "search_not_configured") {
		t.Error(code, raw)
	}
	if code, _, _ := w.do("DELETE", path, ""); code != http.StatusOK {
		t.Error(code)
	}
	if code, _, _ := w.do("GET", path, ""); code != http.StatusNotFound {
		t.Error(code)
	}
}

func TestPeopleShowCountsOfWhatIsKnownNeverTheValues(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := w.store.Seen(ctx, 5, "Ann", "", w.now); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"SECRET-A", "SECRET-B"} {
		if err := w.store.Learn(ctx, 5, profile.Fact{Kind: profile.Tech, Value: v}, w.now); err != nil {
			t.Fatal(err)
		}
	}
	_, _, raw := w.do("GET", "/api/people", "")
	if !strings.Contains(raw, `"knows":{"tech":2}`) || !strings.Contains(raw, `"learning":true`) || !strings.Contains(raw, `"brief":{"on":false,"hour":9}`) || strings.Contains(raw, "SECRET") {
		t.Fatal(raw)
	}
	if code, _, _ := w.do("DELETE", "/api/people/5/data", ""); code != http.StatusOK {
		t.Fatal(code)
	}
	if _, _, raw := w.do("GET", "/api/people", ""); !strings.Contains(raw, `"knows":{}`) {
		t.Error("erase leaves facts:", raw)
	}
}

func TestTheNewSettingsAreKeptByAnOlderPanelAndChecked(t *testing.T) {
	w := newWorld(t)
	_, got, _ := w.do("GET", "/api/settings", "")
	if got["knowledge"].(map[string]any)["daily_refresh_calls"] != float64(200) || got["groups"].(map[string]any)["daily_limit"] != float64(3000) {
		t.Fatal(got)
	}
	code, got, _ := w.do("PUT", "/api/settings", `{"version":0,"groups":{"mode":"all","daily_limit":-1}}`)
	if code != http.StatusUnprocessableEntity || got["field"] != "groups.daily_limit" {
		t.Error(code, got)
	}
	code, got, _ = w.do("PUT", "/api/settings", `{"version":0,"knowledge":{"refresh":true,"daily_refresh_calls":2001}}`)
	if code != http.StatusUnprocessableEntity || got["field"] != "knowledge.daily_refresh_calls" {
		t.Error(code, got)
	}
}
