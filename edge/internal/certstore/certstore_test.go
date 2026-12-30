package certstore

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
)

func two(t *testing.T) (*Server, *Client, *Client) {
	t.Helper()
	s := NewServer(&certmagic.FileStorage{Path: t.TempDir()}, t.TempDir(), slog.New(slog.DiscardHandler))
	web := httptest.NewServer(s)
	t.Cleanup(web.Close)
	a, b := NewClient(web.URL, web.Client()), NewClient(web.URL, web.Client())
	a.retry, b.retry = 10*time.Millisecond, 10*time.Millisecond
	return s, a, b
}

func TestWhatOneEdgeStoresAnotherReads(t *testing.T) {
	_, a, b := two(t)
	ctx := context.Background()
	const key = "certificates/ca/shop.example.com/shop.example.com.crt"
	if _, err := b.Load(ctx, key); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing key: %v", err)
	}
	if err := a.Store(ctx, key, []byte("cert")); err != nil {
		t.Fatal(err)
	}
	v, err := b.Load(ctx, key)
	if err != nil || string(v) != "cert" || !b.Exists(ctx, key) {
		t.Fatalf("%q %v", v, err)
	}
	info, err := b.Stat(ctx, key)
	if err != nil || info.Size != 4 || !info.IsTerminal {
		t.Fatalf("stat: %+v %v", info, err)
	}
	list, err := b.List(ctx, "certificates/ca", true)
	if err != nil || len(list) == 0 {
		t.Fatalf("list: %v %v", list, err)
	}
	if err := b.Delete(ctx, key); err != nil || a.Exists(ctx, key) {
		t.Fatalf("delete: %v", err)
	}
}

func TestKeysCannotLeaveTheStorage(t *testing.T) {
	_, a, _ := two(t)
	for _, key := range []string{"../x", "/etc/passwd", "a/../../b", "", "."} {
		if err := a.Store(context.Background(), key, []byte("x")); err == nil {
			t.Errorf("%q was accepted", key)
		}
	}
}

func TestALockIsHeldByOneEdgeAtATime(t *testing.T) {
	s, a, b := two(t)
	ctx := context.Background()
	if err := a.Lock(ctx, "issue_x"); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if err := b.Lock(short, "issue_x"); err == nil {
		t.Fatal("two edges hold one lock")
	}
	if err := a.Unlock(ctx, "issue_x"); err != nil {
		t.Fatal(err)
	}
	if err := b.Lock(ctx, "issue_x"); err != nil {
		t.Fatal(err)
	}
	// An edge that stops renewing loses its lock.
	s.now = func() time.Time { return time.Now().Add(2 * leaseFor) }
	if err := a.Lock(ctx, "issue_x"); err != nil {
		t.Fatalf("a dead edge kept the lock: %v", err)
	}
}

func TestAnUnreachableMainServerIsAnError(t *testing.T) {
	c := NewClient("http://127.0.0.1:1", http.DefaultClient)
	if err := c.Lock(context.Background(), "x"); err == nil {
		t.Fatal("locked without a server")
	}
}
