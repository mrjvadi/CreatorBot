package hub

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/panel/internal/console"
	"github.com/mrjvadi/panel/internal/session"
)

type reportsConsole struct {
	*fakeConsole
	asked []int
	err   error
}

func (c *reportsConsole) AdminReports(_ context.Context, days int) (creatorv1.Reports, error) {
	c.asked = append(c.asked, days)
	if c.err != nil {
		return creatorv1.Reports{}, c.err
	}
	return creatorv1.Reports{Days: days, RevenueAsset: "TON", Daily: []creatorv1.ReportDay{{Day: "2026-12-10"}}}, nil
}

func reportsHub(t *testing.T, con console.Console) *harness {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	sessions, _ := session.New([]byte(strings.Repeat("s", 32)), true)
	hs := &harness{t: t, now: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC), up: upstream(t)}
	h, err := New(Config{PublicURL: public, BotToken: botToken, BotUsername: "hubbot", Key: priv,
		Console: con, Telegram: &fakeTelegram{}, Admins: []int64{900}},
		sessions, &fakeDir{}, func() time.Time { return hs.now }, slog.New(slog.NewTextHandler(&strings.Builder{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	hs.h = h
	return hs
}

func TestAdminReportsIsAdminOnlyAndTakesOnlyThreeWindows(t *testing.T) {
	rc := &reportsConsole{fakeConsole: &fakeConsole{}}
	hs := reportsHub(t, rc)
	user, admin := hs.login(100), hs.login(900)

	expect(t, hs.do("GET", "/api/admin/reports", nil, nil, ""), http.StatusUnauthorized)
	expect(t, hs.do("GET", "/api/admin/reports?days=7", user, nil, ""), http.StatusForbidden)
	if len(rc.asked) != 0 {
		t.Fatalf("a non-admin reached creator: %v", rc.asked)
	}
	for _, bad := range []string{"0", "1", "8", "31", "365", "-7", "abc", "7%3Bdrop", "99999999999999999999"} {
		expect(t, hs.do("GET", "/api/admin/reports?days="+bad, admin, nil, ""), http.StatusBadRequest)
	}
	if len(rc.asked) != 0 {
		t.Fatalf("a bad window reached creator: %v", rc.asked)
	}
	for q, want := range map[string]int{"": 30, "?days=7": 7, "?days=30": 30, "?days=90": 90} {
		w := hs.do("GET", "/api/admin/reports"+q, admin, nil, "")
		expect(t, w, http.StatusOK)
		var got creatorv1.Reports
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Days != want {
			t.Fatalf("%q: %v %s", q, err, w.Body.String())
		}
	}
	// Read only.
	expect(t, hs.do("POST", "/api/admin/reports", admin, origin, `{}`), http.StatusNotFound)
}

func TestAdminReportsMapsUpstreamErrors(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{
		{errorsv1.New(errorsv1.CodeUnavailable, "creator is down"), http.StatusServiceUnavailable},
		{errorsv1.New(errorsv1.CodePermissionDenied, "not an operator"), http.StatusForbidden},
		{errorsv1.New(errorsv1.CodeDeadlineExceeded, "slow"), http.StatusGatewayTimeout},
	} {
		hs := reportsHub(t, &reportsConsole{fakeConsole: &fakeConsole{}, err: tc.err})
		w := hs.do("GET", "/api/admin/reports?days=30", hs.login(900), nil, "")
		expect(t, w, tc.code)
	}
	// A console without reports is "not configured", not a crash.
	hs := reportsHub(t, &fakeConsole{})
	expect(t, hs.do("GET", "/api/admin/reports", hs.login(900), nil, ""), http.StatusServiceUnavailable)
}
