package notify_test

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/creator/internal/notify"
)

// topup inserts a top-up already in the given state, decided at `decided`.
func (f *fixture) topup(user, state string, minor int64, note string, decided time.Time) int64 {
	f.t.Helper()
	var id int64
	var when any
	if state == "approved" || state == "rejected" {
		when = decided
	}
	err := f.pool.QueryRow(f.ctx, `insert into topups (user_id, amount_minor, amount_asset, method, state, note, decided_by, decided_at)
		values ($1, $2, 'TON', 'ton', $3::topup_state, $4, 'op', $5) returning id`, user, minor, state, note, when).Scan(&id)
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fixture) topupNotices(id int64) []string {
	rows, err := f.pool.Query(f.ctx, `select kind || case when sent_at is not null then ':sent' when gave_up_at is not null then ':gaveup' else ':claimed' end
		from topup_notices where topup_id = $1 order by kind`, id)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		out = append(out, s)
	}
	return out
}

func topupRig(t *testing.T, send notify.Sender) (*fixture, *clock, *notify.TopupSweeper, *fakeSender) {
	t.Helper()
	f := newFixture(t)
	clk := &clock{t: T0}
	fs := &fakeSender{}
	if send == nil {
		send = fs
	}
	sw, err := notify.NewTopupSweeper(notify.TopupPG{Pool: f.pool}, send, clk.now,
		notify.TopupConfig{WalletBotUsername: "@walletbot", Pace: time.Microsecond}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return f, clk, sw, fs
}

func TestTopupCreditedIsAnnouncedOnceWithAmountAndWalletButton(t *testing.T) {
	f, _, sw, fs := topupRig(t, nil)
	id := f.topup("user:42", "approved", 2_500_000_000, "ton tx abc", T0.Add(-time.Minute))
	f.topup("user:43", "pending", 1_000_000_000, "", T0)
	f.topup("user:44", "crediting", 1_000_000_000, "", T0)
	for i := 0; i < 3; i++ {
		if _, err := sw.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if fs.count() != 1 {
		t.Fatalf("%d messages, want 1: %+v", fs.count(), fs.sent)
	}
	m := fs.sent[0]
	if m.chat != 42 || !strings.Contains(m.text, "2.5 TON") || !strings.Contains(m.text, "اضافه شد") || !strings.HasPrefix(m.text, "<b>🟢 ") {
		t.Fatalf("%+v", m)
	}
	if m.kb == nil || m.kb.InlineKeyboard[0][0].URL != "https://t.me/walletbot" {
		t.Fatalf("button: %+v", m.kb)
	}
	if n := f.topupNotices(id); len(n) != 1 || n[0] != "approved:sent" {
		t.Fatalf("%v", n)
	}
}

func TestTopupRejectedIsAnnouncedWithEscapedNote(t *testing.T) {
	f, _, sw, fs := topupRig(t, nil)
	f.topup("user:42", "rejected", 1_000_000_000, "<b>no</b> & done", T0.Add(-time.Minute))
	if _, err := sw.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fs.count() != 1 {
		t.Fatalf("%+v", fs.sent)
	}
	txt := fs.sent[0].text
	if !strings.Contains(txt, "رد شد") || !strings.Contains(txt, "1 TON") || !strings.Contains(txt, "&lt;b&gt;no&lt;/b&gt; &amp; done") || strings.Contains(txt, "<b>no") || !strings.HasPrefix(txt, "<b>🔴 ") {
		t.Fatalf("%s", txt)
	}
}

func TestTopupDecisionsOlderThanTheWindowAreNotNews(t *testing.T) {
	f, _, sw, fs := topupRig(t, nil)
	f.topup("user:42", "approved", 1_000_000_000, "", T0.Add(-3*24*time.Hour))
	if _, err := sw.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fs.count() != 0 {
		t.Fatalf("%+v", fs.sent)
	}
}

func TestTopupTransientFailureIsRetriedPermanentIsNotAndTheTopupIsUntouched(t *testing.T) {
	f, _, sw, fs := topupRig(t, nil)
	fs.errs = []error{errors.New("network down")}
	id := f.topup("user:42", "approved", 1_000_000_000, "", T0.Add(-time.Minute))
	r, err := sw.Sweep(context.Background())
	if err != nil || r.Retry != 1 || fs.count() != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	if n := f.topupNotices(id); len(n) != 0 {
		t.Fatalf("claim must be released: %v", n)
	}
	if r, _ = sw.Sweep(context.Background()); r.Sent != 1 {
		t.Fatalf("%+v", r)
	}
	// Permanent refusal: given up, never retried.
	id2 := f.topup("user:43", "rejected", 1_000_000_000, "", T0.Add(-time.Minute))
	fs.errs = []error{&tg.APIError{Code: 403, Description: "Forbidden: bot was blocked by the user"}}
	if r, _ = sw.Sweep(context.Background()); r.GaveUp != 1 {
		t.Fatalf("%+v", r)
	}
	if r, _ = sw.Sweep(context.Background()); r.Sent+r.Retry+r.GaveUp != 0 {
		t.Fatalf("%+v", r)
	}
	if n := f.topupNotices(id2); len(n) != 1 || n[0] != "rejected:gaveup" {
		t.Fatalf("%v", n)
	}
	var state string
	if err := f.pool.QueryRow(f.ctx, `select state::text from topups where id=$1`, id2).Scan(&state); err != nil || state != "rejected" {
		t.Fatalf("topup changed: %s %v", state, err)
	}
}

func TestTopupTwoSweepersNeverSendTwice(t *testing.T) {
	f, clk, _, fs := topupRig(t, nil)
	for i := 0; i < 20; i++ {
		f.topup("user:42", "approved", 1_000_000_000, "", T0.Add(-time.Minute))
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		sw, err := notify.NewTopupSweeper(notify.TopupPG{Pool: f.pool}, fs, clk.now, notify.TopupConfig{Pace: time.Microsecond}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = sw.Sweep(context.Background()) }()
	}
	wg.Wait()
	if fs.count() != 20 {
		t.Fatalf("%d messages for 20 top-ups", fs.count())
	}
}

func TestTopupCrashedClaimIsTakenOverOnlyWhenStale(t *testing.T) {
	f, clk, sw, fs := topupRig(t, nil)
	id := f.topup("user:42", "approved", 1_000_000_000, "", T0.Add(-time.Minute))
	f.exec(`insert into topup_notices (topup_id, kind, claimed_at) values ($1, 'approved', $2)`, id, T0.Add(-time.Minute))
	if _, err := sw.Sweep(context.Background()); err != nil || fs.count() != 0 {
		t.Fatalf("a live claim must hold: %v %d", err, fs.count())
	}
	clk.set(T0.Add(20 * time.Minute))
	if _, err := sw.Sweep(context.Background()); err != nil || fs.count() != 1 {
		t.Fatalf("a stale claim must be taken over: %v %d", err, fs.count())
	}
}

func TestTopupTokenPrefersWalletbotAndFallsBackToCreatorbot(t *testing.T) {
	cases := []struct {
		topup, creator, want string
		fromCreator          bool
	}{
		{"w:1", "c:1", "w:1", false},
		{" w:1 ", "c:1", "w:1", false},
		{"w:1", "", "w:1", false},
		{"", "c:1", "c:1", true},
		{"  ", " c:1 ", "c:1", true},
		{"", "", "", true},
	}
	for _, c := range cases {
		got, fb := notify.TopupToken(c.topup, c.creator)
		if got != c.want || fb != c.fromCreator {
			t.Errorf("TopupToken(%q,%q) = %q,%v; want %q,%v", c.topup, c.creator, got, fb, c.want, c.fromCreator)
		}
	}
}
