package bottoken

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/secretbox"
)

const (
	envToken = "8000000001:env-env-env-env-env-env-env-env"
	newToken = "8000000002:new-new-new-new-new-new-new-new"
	badToken = "8000000003:bad-bad-bad-bad-bad-bad-bad-bad"
)

// world is the token service and Telegram as a follower sees them.
type world struct {
	mu      sync.Mutex
	box     *secretbox.Box
	saved   []byte
	rev     int64
	down    bool
	revoked map[string]bool
	asked   []pbotv1.TokenRequest
}

func newWorld(t *testing.T) *world {
	t.Helper()
	box, err := secretbox.New(strings.Repeat("cd", 32))
	if err != nil {
		t.Fatal(err)
	}
	return &world{box: box, revoked: map[string]bool{badToken: true}}
}

func (w *world) save(t *testing.T, token string) {
	t.Helper()
	var sealed []byte
	if token != "" {
		var err error
		if sealed, err = w.box.Seal(token, pbotv1.TokenAAD(pbotv1.Wallet)); err != nil {
			t.Fatal(err)
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.saved, w.rev = sealed, w.rev+1
}

func (w *world) fetch(_ context.Context, req pbotv1.TokenRequest) (pbotv1.TokenReply, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.down {
		return pbotv1.TokenReply{}, errors.New("no responders")
	}
	w.asked = append(w.asked, req)
	return pbotv1.TokenReply{Revision: w.rev, Sealed: w.saved}, nil
}

func (w *world) me(_ context.Context, token string) (tg.User, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.revoked[token] {
		return tg.User{}, &tg.APIError{Code: 401}
	}
	return tg.User{ID: int64(8_000_000_000) + int64(token[9]-'0'), Username: "b" + token[9:10]}, nil
}

func (w *world) follower(box *secretbox.Box) *Follower {
	return New(Config{Bot: pbotv1.Wallet, Service: "walletbot", Env: envToken, Box: box, Fetch: w.fetch, Me: w.me,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Every: 5 * time.Millisecond, Grace: 300 * time.Millisecond, Verify: time.Millisecond})
}

func TestStartTakesTheSavedTokenElseTheEnvironments(t *testing.T) {
	cases := map[string]struct {
		arrange func(*testing.T, *world)
		box     bool
		want    string
		problem string
	}{
		"nothing saved":      {func(*testing.T, *world) {}, true, envToken, ""},
		"saved":              {func(t *testing.T, w *world) { w.save(t, newToken) }, true, newToken, ""},
		"service down":       {func(t *testing.T, w *world) { w.save(t, newToken); w.down = true }, true, envToken, ""},
		"no key":             {func(t *testing.T, w *world) { w.save(t, newToken) }, false, envToken, pbotv1.TokenCannotOpen},
		"saved one rejected": {func(t *testing.T, w *world) { w.save(t, badToken) }, true, envToken, pbotv1.TokenRejected},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			c.arrange(t, w)
			box := w.box
			if !c.box {
				box = &secretbox.Box{}
			}
			f := w.follower(box)
			if got := f.Start(context.Background()); got.Value != c.want || got.Saved != (c.want == newToken) {
				t.Fatalf("got bot %d saved %v", got.BotID, got.Saved)
			}
			if w.down {
				return
			}
			_, _ = f.refresh(context.Background()) // the next report says what happened
			if last := w.asked[len(w.asked)-1]; last.Problem != c.problem || last.BotID == 0 {
				t.Fatalf("reported %+v", last)
			}
		})
	}
}

// poller records, for every session, the token the client sends and how many
// sessions ran at once.
type poller struct {
	mu       sync.Mutex
	client   *tg.Client
	live     int
	most     int
	sessions []string
	fail     map[string]error
}

func newPoller(t *testing.T, fail map[string]error) *poller {
	t.Helper()
	p := &poller{fail: fail}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		token, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/bot"), "/")
		_ = json.NewEncoder(rw).Encode(map[string]any{"ok": true, "result": map[string]any{"id": 1, "username": token}})
	}))
	t.Cleanup(srv.Close)
	client, err := tg.New(envToken, tg.WithBase(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	p.client = client
	return p
}

func (p *poller) serve(ctx context.Context) error {
	me, err := p.client.GetMe(ctx)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.live++
	p.most = max(p.most, p.live)
	p.sessions = append(p.sessions, me.Username)
	failure := p.fail[me.Username]
	p.mu.Unlock()
	if failure == nil {
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond) // a poller takes a moment to stop
	}
	p.mu.Lock()
	p.live--
	p.mu.Unlock()
	return failure
}

func (p *poller) wait(t *testing.T, sessions int) {
	t.Helper()
	for range 600 {
		p.mu.Lock()
		n := len(p.sessions)
		p.mu.Unlock()
		if n >= sessions {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("session %d never started", sessions)
}

func run(f *Follower, p *poller) (context.CancelFunc, <-chan error) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.Poll(ctx, p.client, p.serve) }()
	return cancel, done
}

func TestASwitchAndBackKeepOnePoller(t *testing.T) {
	w := newWorld(t)
	f, p := w.follower(w.box), newPoller(t, nil)
	cancel, done := run(f, p)
	p.wait(t, 1)
	w.save(t, newToken)
	p.wait(t, 2)
	w.save(t, badToken) // refused: the running one is not disturbed
	time.Sleep(50 * time.Millisecond)
	w.save(t, "") // back to the environment's
	p.wait(t, 3)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	want := []string{envToken, newToken, envToken}
	if strings.Join(p.sessions, " ") != strings.Join(want, " ") || p.most != 1 || p.live != 0 {
		t.Fatalf("%d sessions, %d at once, %d left", len(p.sessions), p.most, p.live)
	}
}

func TestARevokedRunningTokenWaitsForTheNextOne(t *testing.T) {
	w := newWorld(t)
	f, p := w.follower(w.box), newPoller(t, map[string]error{envToken: tg.ErrTokenRejected})
	cancel, done := run(f, p)
	p.wait(t, 1)
	w.save(t, newToken)
	p.wait(t, 2)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	gone := w.follower(w.box)
	w.save(t, "")
	_, done = run(gone, newPoller(t, map[string]error{envToken: tg.ErrTokenRejected}))
	select {
	case err := <-done:
		if !errors.Is(err, tg.ErrTokenRejected) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("did not give up")
	}
}

func TestKeepHoldsASenderOnTheCurrentToken(t *testing.T) {
	w := newWorld(t)
	f, p := w.follower(w.box), newPoller(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	told := make(chan Token, 4)
	done := make(chan struct{})
	go func() { defer close(done); f.Keep(ctx, p.client, func(tok Token) { told <- tok }) }()
	<-told
	w.save(t, newToken)
	select {
	case got := <-told:
		me, err := p.client.GetMe(ctx)
		if err != nil || me.Username != newToken || !got.Saved {
			t.Fatalf("saved %v %v", got.Saved, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("never told")
	}
	cancel()
	<-done
}

func TestWithoutABusTheEnvironmentsTokenIsUsed(t *testing.T) {
	f := Service{Name: "walletbot", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}.Follow(context.Background(), pbotv1.Wallet, envToken)
	if got := f.Current(); got.Value != envToken || got.Saved {
		t.Fatal("not the environment's")
	}
}
