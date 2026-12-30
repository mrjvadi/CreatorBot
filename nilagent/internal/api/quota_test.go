package api

import (
	"strings"
	"testing"
	"time"
)

type outage struct{ since time.Time }

func (o outage) Since() time.Time { return o.since }

func TestStatusSaysSinceWhenTheLimitIsReached(t *testing.T) {
	w := newWorld(t)
	if _, _, raw := w.do("GET", "/api/status", ""); !strings.Contains(raw, `"model_limited_since":null`) {
		t.Errorf("no outage: %s", raw)
	}
	w.api.Quota = outage{time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)}
	if _, _, raw := w.do("GET", "/api/status", ""); !strings.Contains(raw, `"model_limited_since":"2026-12-25T08:00:00Z"`) {
		t.Errorf("outage: %s", raw)
	}
}
