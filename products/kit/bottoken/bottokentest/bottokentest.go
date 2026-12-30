// Package bottokentest is what a service needs to test how it follows a bot
// token: a bus, the token service on it and a Telegram that records who polls.
package bottokentest

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/nats-io/nats.go"

	"github.com/mrjvadi/products/kit/bottoken"
	"github.com/mrjvadi/products/kit/secretbox"
)

// Key is the token key the fake service seals with.
const Key = "efefefefefefefefefefefefefefefefefefefefefefefefefefefefefefefef"

const serverIn = "devstack/deploy-prod/.build/redesign/natsbin/nats-server"

// Bus starts a nats-server on a free port.
func Bus(t testing.TB) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	cmd := exec.Command(binary(t), "-a", "127.0.0.1", "-p", fmt.Sprint(port)) //nolint:gosec // the test binary this repository ships
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	url := fmt.Sprintf("nats://127.0.0.1:%d", port)
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if c, err := nats.Connect(url); err == nil {
			c.Close()
			return url
		}
	}
	t.Fatal("nats-server did not come up")
	return ""
}

func binary(t testing.TB) string {
	t.Helper()
	if p, err := exec.LookPath("nats-server"); err == nil {
		return p
	}
	wd, _ := os.Getwd()
	for dir := wd; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		p := filepath.Join(dir, serverIn)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	t.Fatal("no nats-server on PATH or in " + serverIn)
	return ""
}

// Tokens is the token service of one bot; Save changes what it hands out.
type Tokens struct {
	t   testing.TB
	bot string
	box *secretbox.Box

	mu     sync.Mutex
	sealed []byte
	rev    int64
}

// Serve answers bot's subject on conn and sets the key in the environment.
func Serve(t *testing.T, conn *natsx.Conn, bot string) *Tokens {
	t.Helper()
	t.Setenv(bottoken.KeyEnv, Key)
	box, err := secretbox.New(Key)
	if err != nil {
		t.Fatal(err)
	}
	s := &Tokens{t: t, bot: bot, box: box}
	err = conn.QueueRespond(pbotv1.SubjToken(bot), "test", func(context.Context, []byte) (any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return errorsv1.Ok(pbotv1.TokenReply{Revision: s.rev, Sealed: s.sealed}), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Save stores token; "" goes back to the environment's.
func (s *Tokens) Save(token string) {
	s.t.Helper()
	var sealed []byte
	if token != "" {
		var err error
		if sealed, err = s.box.Seal(token, pbotv1.TokenAAD(s.bot)); err != nil {
			s.t.Fatal(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sealed, s.rev = sealed, s.rev+1
}

// Telegram answers every method and records the tokens that poll.
type Telegram struct {
	URL string

	mu    sync.Mutex
	polls []string // the token of each getUpdates, in order
}

// NewTelegram starts one.
func NewTelegram(t testing.TB) *Telegram {
	t.Helper()
	f := &Telegram{}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

func (f *Telegram) serve(w http.ResponseWriter, r *http.Request) {
	token, method, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/bot"), "/")
	var result any = true
	switch method {
	case "getMe":
		var id int64
		_, _ = fmt.Sscanf(token, "%d:", &id)
		result = map[string]any{"id": id, "is_bot": true, "username": fmt.Sprintf("bot%d", id)}
	case "getUpdates":
		f.mu.Lock()
		f.polls = append(f.polls, token)
		f.mu.Unlock()
		select { // a long poll with nothing to say
		case <-r.Context().Done():
		case <-time.After(200 * time.Millisecond):
		}
		result = []any{}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

// Polls is the token of every poll so far.
func (f *Telegram) Polls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.polls)
}

// Switched waits until token polls, then checks that whoever polled before has
// stopped for good.
func (f *Telegram) Switched(t testing.TB, token string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if slices.Contains(f.Polls(), token) {
			time.Sleep(600 * time.Millisecond)
			polls := f.Polls()
			after := polls[slices.Index(polls, token):]
			if slices.ContainsFunc(after, func(p string) bool { return p != token }) {
				t.Fatal("two bots are polling")
			}
			return
		}
	}
	t.Fatalf("the new token never polled (%d polls)", len(f.Polls()))
}
