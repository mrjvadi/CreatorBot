package payhttp

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestTheEdgesTimeIsOnlyAHint(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	for header, want := range map[string]time.Time{
		"":                     now,
		"yesterday":            now,
		"2026-03-10T13:00:00Z": now, // the future
		"2026-03-01T12:00:00Z": now, // too old
		"2026-03-09T12:00:00Z": now.Add(-24 * time.Hour),
	} {
		r := httptest.NewRequest("POST", "/pay/deposit/x", nil)
		r.Header.Set(ReceivedAtHeader, header)
		if got := arrived(r, now); !got.Equal(want) {
			t.Error(header, got)
		}
	}
}
