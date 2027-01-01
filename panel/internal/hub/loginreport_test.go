package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	"github.com/mrjvadi/platform-sdk-go/redisx"

	"github.com/mrjvadi/panel/internal/auth"
)

// LAW-MONITOR-02: a successful entry and a failed login each report one
// readable security event, and no credential rides in it.

type loginSink struct {
	mu     sync.Mutex
	events []monitorv1.LoginEvent
}

func (s *loginSink) report(_ context.Context, e monitorv1.LoginEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
	return nil
}

func (s *loginSink) wait(t *testing.T, n int) []monitorv1.LoginEvent {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		got := append([]monitorv1.LoginEvent(nil), s.events...)
		s.mu.Unlock()
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d login events reported, want %d", len(got), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestTelegramLoginSuccessAndFailureAreReported(t *testing.T) {
	hs := newHarness(t)
	sink := &loginSink{}
	hs.h.cfg.LoginEvents = sink.report

	q := auth.Sign(botToken, map[string]string{
		"id": "100", "first_name": "Ali", "username": "ali",
		"auth_date": strconv.FormatInt(hs.now.Unix(), 10),
	})
	if w := hs.do("GET", "/auth/telegram?"+q.Encode(), nil, nil, ""); w.Code != http.StatusSeeOther {
		t.Fatalf("login: %d", w.Code)
	}
	// A forged widget login naming somebody else: refused, and the event
	// must not attribute the claimed identity.
	forged := auth.Sign("999999:WRONG-TOKEN", map[string]string{
		"id": "200", "first_name": "Victim", "username": "victim",
		"auth_date": strconv.FormatInt(hs.now.Unix(), 10),
	})
	if w := hs.do("GET", "/auth/telegram?"+forged.Encode(), nil, nil, ""); w.Code != http.StatusForbidden {
		t.Fatalf("forged login: %d", w.Code)
	}

	events := sink.wait(t, 2)
	var ok, bad monitorv1.LoginEvent
	for _, e := range events {
		if e.Outcome == monitorv1.LoginSuccess {
			ok = e
		} else {
			bad = e
		}
	}
	if ok.Outcome != monitorv1.LoginSuccess || ok.Method != monitorv1.LoginTelegram ||
		ok.TelegramID != 100 || ok.Name != "Ali" || ok.Username != "ali" {
		t.Errorf("success event: %+v", ok)
	}
	if bad.Outcome != monitorv1.LoginFailure || bad.Reason != monitorv1.LoginReasonUnverified ||
		bad.TelegramID != 0 || bad.Name != "" || bad.Username != "" {
		t.Errorf("failure event attributes an unverified identity: %+v", bad)
	}
	raw, _ := json.Marshal(events)
	if strings.Contains(string(raw), botToken) || strings.Contains(string(raw), forged.Get("hash")) {
		t.Errorf("a credential rode in the event: %s", raw)
	}
}

type fakeAuthStore struct {
	mu     sync.Mutex
	values map[string]string
	counts map[string]int64
}

func (f *fakeAuthStore) Incr(_ context.Context, key string, delta int64, _ time.Duration) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counts[key] += delta
	return f.counts[key], nil
}

func (f *fakeAuthStore) GetDel(_ context.Context, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.values[key]
	delete(f.values, key)
	if !ok {
		return "", redisx.ErrNil
	}
	return v, nil
}

func (f *fakeAuthStore) Get(_ context.Context, key string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.values[key]
	if !ok {
		return "", redisx.ErrNil
	}
	return v, nil
}

func (f *fakeAuthStore) Set(_ context.Context, key, value string, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.values[key] = value
	return nil
}

func TestPasswordLoginFailureIsReportedWithoutThePassword(t *testing.T) {
	hs := newHarness(t)
	sink := &loginSink{}
	hs.h.cfg.LoginEvents = sink.report
	hs.h.cfg.PanelAuth = &fakeAuthStore{values: map[string]string{}, counts: map[string]int64{}}

	body := `{"telegram_id":"100","password":"the guessed password"}`
	w := hs.do("POST", "/auth/password", nil, map[string]string{"Origin": public}, body)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("password login: %d", w.Code)
	}
	events := sink.wait(t, 1)
	e := events[0]
	if e.Outcome != monitorv1.LoginFailure || e.Method != monitorv1.LoginPassword ||
		e.Reason != monitorv1.LoginReasonBadPassword || e.TelegramID != 100 || !e.Claimed {
		t.Errorf("failure event: %+v", e)
	}
	raw, _ := json.Marshal(e)
	if strings.Contains(string(raw), "guessed") {
		t.Errorf("the password rode in the event: %s", raw)
	}
}
