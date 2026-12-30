package run

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
	"github.com/mrjvadi/platform-sdk-go/tg"
)

func TestParseAPIBase(t *testing.T) {
	ok := map[string]string{
		"":                           "",
		"   ":                        "",
		"http://localhost:8081":      "http://localhost:8081",
		"https://bot-api.internal":   "https://bot-api.internal",
		"http://botapi:8081/":        "http://botapi:8081",
		"https://example.com/prefix": "https://example.com/prefix",
	}
	for in, want := range ok {
		got, err := ParseAPIBase(in)
		if err != nil || got != want {
			t.Errorf("ParseAPIBase(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"ftp://host", "localhost:8081", "/relative/path", "//host", "http://",
		"http://host?x=1", "http://host/?", "http://host#frag", "http://u:p@host", "://x",
	}
	for _, in := range bad {
		if got, err := ParseAPIBase(in); err == nil {
			t.Errorf("ParseAPIBase(%q) = %q, nil; want an error", in, got)
		}
	}
}

type fakeMe struct {
	me  tg.User
	err error
}

func (f fakeMe) GetMe(context.Context) (tg.User, error) { return f.me, f.err }

func TestAnUnacceptedTokenIsFinalButANetworkErrorIsNot(t *testing.T) {
	_, err := Handshake(context.Background(), fakeMe{err: &tg.APIError{Code: 401}})
	if Code(err) != productv1.ExitConfigInvalid {
		t.Fatalf("401: code %d", Code(err))
	}
	_, err = Handshake(context.Background(), fakeMe{err: errors.New("dial tcp: timeout")})
	if Code(err) != productv1.ExitFailure {
		t.Fatalf("network: code %d", Code(err))
	}
	me, err := Handshake(context.Background(), fakeMe{me: tg.User{Username: "x_bot"}})
	if err != nil || me.Username != "x_bot" {
		t.Fatal(me, err)
	}
}

func TestGetMeGoesToConfiguredBase(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = w.Write([]byte(`{"ok":true,"result":{"id":7,"is_bot":true,"username":"fake_bot"}}`))
	}))
	defer srv.Close()
	t.Setenv(EnvTelegramAPIBase, srv.URL+"/")

	_, me, err := DialTelegram(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)), "123:abc")
	if err != nil {
		t.Fatal(err)
	}
	if me.Username != "fake_bot" || !strings.HasSuffix(path, "/bot123:abc/getMe") {
		t.Errorf("got user %q path %q", me.Username, path)
	}
}

func TestABadAPIBaseIsAFinalConfigurationError(t *testing.T) {
	t.Setenv(EnvTelegramAPIBase, "ftp://host")
	_, _, err := DialTelegram(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)), "1:a")
	if Code(err) != productv1.ExitConfigInvalid {
		t.Fatalf("code %d from %v", Code(err), err)
	}
}
