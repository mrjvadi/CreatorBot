package bottoken

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
)

// The monitor's case: nothing in the environment at start.
func TestAFirstSavedTokenStartsTheBotAndRemovingItStopsIt(t *testing.T) {
	w := newWorld(t)
	f := New(Config{Bot: pbotv1.Wallet, Service: "walletbot", Box: w.box, Fetch: w.fetch, Me: w.me,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Every: 5 * time.Millisecond})
	p := newPoller(t, nil)
	cancel, done := run(f, p)
	time.Sleep(30 * time.Millisecond)
	w.save(t, newToken)
	p.wait(t, 1)
	w.save(t, "")
	for range 600 {
		if f.Current().Value == "" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(p.sessions) != 1 || p.sessions[0] != newToken || p.live != 0 || f.Current().Value != "" {
		t.Fatalf("%d sessions, %d live", len(p.sessions), p.live)
	}
	if last := w.asked[len(w.asked)-1]; !last.NoEnv || last.Saved {
		t.Fatalf("reported %+v", last)
	}
}

func TestARevokedTokenIsReported(t *testing.T) {
	w := newWorld(t)
	f := w.follower(w.box)
	f.Start(context.Background())
	w.revoked[envToken] = true
	time.Sleep(5 * time.Millisecond)
	_, _ = f.refresh(context.Background())
	if last := w.asked[len(w.asked)-1]; last.Problem != pbotv1.TokenRevoked {
		t.Fatalf("reported %+v", last)
	}
}
