package hub

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	creatorv1 "github.com/mrjvadi/platform-contracts/creator/v1"
	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"

	"github.com/mrjvadi/panel/internal/session"
)

type tokenConsole struct {
	*fakeConsole
	ops []string
	err error
}

func (c *tokenConsole) InstanceToken(_ context.Context, user, id string) (creatorv1.InstanceToken, error) {
	c.ops = append(c.ops, "get:"+user+":"+id)
	return creatorv1.InstanceToken{Instance: id}, c.err
}

func (c *tokenConsole) SetInstanceToken(_ context.Context, user, id, token, username, key string) (creatorv1.InstanceToken, error) {
	c.ops = append(c.ops, "set:"+user+":"+id+":"+username+":"+key+":"+strings.Repeat("t", len(token)/len(token)))
	return creatorv1.InstanceToken{Instance: id}, c.err
}

func tokenHarness(t *testing.T) (*harness, *tokenConsole, *fakeTelegram, *bytes.Buffer) {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	sessions, _ := session.New([]byte(strings.Repeat("s", 32)), true)
	tc := &tokenConsole{fakeConsole: &fakeConsole{}}
	ft := &fakeTelegram{}
	var logs bytes.Buffer
	hs := &harness{t: t, now: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC), up: upstream(t)}
	h, err := New(Config{PublicURL: public, BotToken: botToken, BotUsername: "hubbot", Key: priv,
		Console: tc, Telegram: ft, Admins: []int64{900}},
		sessions, &fakeDir{}, func() time.Time { return hs.now }, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	hs.h = h
	return hs, tc, ft, &logs
}

func TestSetTokenUsesTheSessionUserChecksTelegramAndNeverEchoesTheToken(t *testing.T) {
	h, tc, ft, logs := tokenHarness(t)
	const path = "/api/instances/inst-c/token"
	c := h.login(100)
	body := `{"token":"` + validToken + `","key":"once","user":"user:900"}`

	expect(t, h.do("GET", path, nil, nil, ""), http.StatusUnauthorized)
	expect(t, h.do("GET", path, c, nil, ""), http.StatusOK)
	expect(t, h.do("POST", path, nil, origin, body), http.StatusUnauthorized)
	expect(t, h.do("POST", path, c, nil, body), http.StatusForbidden) // not same-origin
	expect(t, h.do("POST", path, c, origin, `{"token":"`+validToken+`"}`), http.StatusBadRequest)
	expect(t, h.do("POST", path, c, origin, `{"token":"nonsense","key":"k"}`), http.StatusBadRequest)
	if len(ft.seen) != 0 {
		t.Fatalf("telegram was asked about a malformed token: %v", ft.seen)
	}
	w := h.do("POST", path, c, origin, `{"token":"bad`+validToken+`","key":"k"}`)
	expect(t, w, http.StatusBadRequest)

	w = h.do("POST", path, c, origin, body)
	expect(t, w, http.StatusOK)
	if got := strings.Join(tc.ops, ","); got != "get:user:100:inst-c,set:user:100:inst-c:myfilesbot:once:t" {
		t.Fatalf("operations: %s", got)
	}
	tc.err = errorsv1.New(errorsv1.CodeFailedPrecondition, "busy "+validToken).WithReason(creatorv1.ReasonBotAlreadyActive)
	w = h.do("POST", path, c, origin, body)
	expect(t, w, http.StatusConflict)
	for _, s := range []string{w.Body.String(), logs.String()} {
		if strings.Contains(s, validToken) {
			t.Fatalf("the token leaked: %.200s", s)
		}
	}
	if !strings.Contains(w.Body.String(), creatorv1.ReasonBotAlreadyActive) {
		t.Fatalf("the reason must reach the app: %s", w.Body.String())
	}
}

func TestTokenRoutesAreOffWithoutTheCapability(t *testing.T) {
	h, _, _ := consoleHarness(t)
	c := h.login(100)
	expect(t, h.do("GET", "/api/instances/x/token", c, nil, ""), http.StatusServiceUnavailable)
}
