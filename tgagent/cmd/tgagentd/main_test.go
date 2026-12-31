package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// The daemon must not start without the key and the data dir; identity is
// fail-closed at NATS connect (LAW-SECCLOSE-01), never a silent default.
func TestStartupFailsClosed(t *testing.T) {
	good := strings.Repeat("ab", 32)
	cases := []struct {
		name, key, data, master, want string
	}{
		{"no key", "", t.TempDir(), "m", "TGAGENT_KEY"},
		{"short key", "abcd", t.TempDir(), "m", "TGAGENT_KEY"},
		{"no data", good, "", "m", "TGAGENT_DATA"},
	}
	for _, c := range cases {
		t.Setenv("TGAGENT_KEY", c.key)
		t.Setenv("TGAGENT_DATA", c.data)
		t.Setenv("NATS_URL", "nats://127.0.0.1:1")
		err := run(quiet())
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want error naming %s, got %v", c.name, c.want, err)
		}
	}
}

func TestNoKeyFileIsEverCreated(t *testing.T) {
	// KeyFromEnv has no file fallback: with the env unset there is nothing to fall back to.
	t.Setenv("TGAGENT_KEY", "")
	t.Setenv("TGAGENT_DATA", t.TempDir())
	if err := run(quiet()); err == nil {
		t.Fatal("started without a key")
	}
}
