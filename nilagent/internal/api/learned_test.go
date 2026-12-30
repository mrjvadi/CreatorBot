package api

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/mrjvadi/nilagent/internal/learned"
)

func TestWhatWasLearnedIsListedCorrectedAndRemoved(t *testing.T) {
	w := newWorld(t)
	e, err := w.store.Keep(context.Background(), learned.Entry{Class: learned.Talk, Intent: "greeting",
		Data: learned.Data{Answers: []string{"a", "b"}}}, []string{"درود"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/learned/" + strconv.FormatInt(e.ID, 10)
	code, got, raw := w.do("GET", "/api/learned?q=درو", "")
	if code != 200 || got["total"] != float64(1) || !strings.Contains(raw, `"days30"`) || !strings.Contains(raw, `"steps":[]`) {
		t.Fatalf("list: %d %s", code, raw)
	}
	if code, _, raw := w.do("PUT", path, `{"answers":["see http://x.example"]}`); code != 422 {
		t.Errorf("a link was taken: %d %s", code, raw)
	}
	if code, _, raw := w.do("PUT", path, `{"answers":["c"]}`); code != 200 {
		t.Errorf("change: %d %s", code, raw)
	}
	if _, _, raw := w.do("GET", "/api/learned", ""); !strings.Contains(raw, `"answers":["c"]`) {
		t.Errorf("not changed: %s", raw)
	}
	for _, want := range []int{200, 404} {
		if code, _, raw := w.do("DELETE", path, ""); code != want {
			t.Errorf("delete: %d %s", code, raw)
		}
	}
	if code, _, raw := w.do("DELETE", "/api/learned", ""); code != 200 {
		t.Errorf("delete all: %d %s", code, raw)
	}
}
