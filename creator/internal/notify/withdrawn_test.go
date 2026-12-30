package notify_test

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/creator/internal/notify"
)

func TestAnOwnerOnAWithdrawnReleaseIsToldOnceWithTheReason(t *testing.T) {
	f := newFixture(t)
	f.exec(`truncate withdrawn_notices`)
	f.add(inst{id: "i1", user: "user:123", title: "Bot", expires: T0.Add(30 * day), renewable: true})
	f.add(inst{id: "i2", user: "user:123", title: "Bot 2", expires: T0.Add(30 * day), renewable: true})
	send := &fakeSender{}
	now := func() time.Time { return T0 }
	sw, err := notify.NewVersionSweeper(notify.WithdrawnPG{Pool: f.pool}, send, now, notify.VersionConfig{Pace: time.Millisecond}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sw.Sweep(context.Background()); err != nil || send.count() != 0 {
		t.Fatalf("a released version was announced as withdrawn: %d %v", send.count(), err)
	}
	f.exec(`update product_versions set released = false, withdrawn_at = now(), withdrawn_reason = 'crashes <b>on</b> start' where id = 'v'`)
	for i := 0; i < 3; i++ {
		if _, err := sw.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if send.count() != 1 {
		t.Fatalf("sent %d notices, want one per owner and release", send.count())
	}
	text := send.sent[0].text
	if !strings.Contains(text, "crashes &lt;b&gt;on&lt;/b&gt; start") || send.sent[0].chat != 123 {
		t.Fatalf("notice: %q to %d", text, send.sent[0].chat)
	}
}
