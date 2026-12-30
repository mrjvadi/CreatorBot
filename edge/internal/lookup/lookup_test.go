package lookup

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
)

type fake struct {
	allowN, routeN atomic.Int64
	allow          bool
	err            error
	gate           chan struct{}
}

func (f *fake) Allow(context.Context, string) (bool, error) {
	f.allowN.Add(1)
	if f.gate != nil {
		<-f.gate
	}
	return f.allow, f.err
}
func (f *fake) Route(context.Context, string) (creatorv1.EdgeRoute, error) {
	f.routeN.Add(1)
	if f.gate != nil {
		<-f.gate
	}
	return creatorv1.EdgeRoute{Found: f.allow, Upstream: "http://x:1"}, f.err
}

func TestTTLsAndErrors(t *testing.T) {
	f := &fake{allow: true}
	now := time.Unix(1000, 0)
	c := NewCached(f, TTLs{})
	c.Now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if ok, _ := c.Allow(context.Background(), "A.example.com"); !ok {
			t.Fatal("want allowed")
		}
	}
	if f.allowN.Load() != 1 {
		t.Fatalf("calls=%d", f.allowN.Load())
	}
	now = now.Add(DefaultTTLs.AllowYes + time.Second)
	c.Allow(context.Background(), "a.example.com")
	if f.allowN.Load() != 2 {
		t.Fatal("positive entry did not expire")
	}
	f.err = errors.New("down")
	if ok, err := c.Allow(context.Background(), "b.example.com"); ok || err == nil {
		t.Fatal("error must deny")
	}
	c.Allow(context.Background(), "b.example.com")
	if f.allowN.Load() != 4 {
		t.Fatal("errors must not be cached")
	}
}

func TestSingleflight(t *testing.T) {
	f := &fake{allow: true, gate: make(chan struct{})}
	c := NewCached(f, TTLs{})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); c.Route(context.Background(), "h.example.com") }()
	}
	for f.routeN.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	close(f.gate)
	wg.Wait()
	if n := f.routeN.Load(); n != 1 {
		t.Fatalf("calls=%d", n)
	}
}

func TestNoSecretNeverCallsOut(t *testing.T) {
	n := &NATS{ServiceID: "edge"}
	if ok, err := n.Allow(context.Background(), "a.example.com"); ok || !errors.Is(err, ErrNotConfigured) {
		t.Fatal("must refuse")
	}
	if _, err := n.Route(context.Background(), "a.example.com"); !errors.Is(err, ErrNotConfigured) {
		t.Fatal("must refuse")
	}
}

func TestServiceKeyMatchesCreator(t *testing.T) {
	// The derivation of creator/internal/auth.ComputeServiceKey, spelled out.
	mac := hmac.New(sha256.New, []byte("secret"))
	mac.Write([]byte("edge"))
	if got, want := ServiceKey("secret", "edge"), hex.EncodeToString(mac.Sum(nil)); got != want {
		t.Fatalf("%s != %s", got, want)
	}
}
