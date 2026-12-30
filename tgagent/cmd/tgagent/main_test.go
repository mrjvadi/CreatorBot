package main

import (
	"context"
	"errors"
	"github.com/mrjvadi/tgagent/internal/accounts"
	"os"
	"strings"
	"testing"
)

func TestMCPWithoutSessionSaysLogin(t *testing.T) {
	t.Setenv("TGAGENT_HOME", t.TempDir()+"/none")
	t.Setenv("TGAGENT_ACCOUNT", "")
	err := withAgent(context.Background(), "", nil)
	if !errors.Is(err, errNoSession) || !strings.Contains(err.Error(), "tgagent login") {
		t.Fatalf("got %v", err)
	}
}

func TestEmptyHomeWithoutSession(t *testing.T) {
	d := t.TempDir()
	if err := os.Chmod(d, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TGAGENT_HOME", d)
	t.Setenv("TGAGENT_ACCOUNT", "")
	err := withAgent(context.Background(), "", nil)
	if err == nil || !strings.Contains(err.Error(), "no accounts") {
		t.Fatalf("got %v", err)
	}
}

func TestLooseHomeRefused(t *testing.T) {
	d := t.TempDir()
	if err := os.Chmod(d, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TGAGENT_HOME", d)
	err := withAgent(context.Background(), "", nil)
	if err == nil || !strings.Contains(err.Error(), "0700") {
		t.Fatalf("loose directory must be refused, got %v", err)
	}
}

func TestToolsListing(t *testing.T) {
	if err := cmdTools(); err != nil {
		t.Fatal(err)
	}
}

func TestUsage(t *testing.T) {
	if run(context.Background(), nil) != 2 || run(context.Background(), []string{"bogus"}) != 2 {
		t.Fatal("unknown command must print usage and exit 2")
	}
}

func TestSeveralAccountsNeedAChoice(t *testing.T) {
	d := t.TempDir()
	os.Chmod(d, 0o700)
	t.Setenv("TGAGENT_HOME", d)
	t.Setenv("TGAGENT_ACCOUNT", "")
	s, _ := accounts.NewStore()
	s.Create("one")
	s.Create("two")
	err := withAgent(context.Background(), "", nil)
	if err == nil || !strings.Contains(err.Error(), "one, two") {
		t.Fatalf("must list the accounts: %v", err)
	}
	// With a choice it reaches the next check (no session yet).
	if err := withAgent(context.Background(), "one", nil); !errors.Is(err, errNoSession) {
		t.Fatalf("got %v", err)
	}
	t.Setenv("TGAGENT_ACCOUNT", "two")
	if err := withAgent(context.Background(), "", nil); !errors.Is(err, errNoSession) {
		t.Fatalf("env: %v", err)
	}
}

func TestRemoteModeNeedsAnAccountAndKey(t *testing.T) {
	t.Setenv("NATS_URL", "nats://127.0.0.1:1")
	t.Setenv("TGAGENT_ACCOUNT", "")
	if err := withRemote(context.Background(), "", nil); err == nil || !strings.Contains(err.Error(), "--account") {
		t.Fatalf("%v", err)
	}
	t.Setenv("TGAGENT_SERVICE_KEY", "")
	t.Setenv("SERVICE_HMAC_SECRET", "")
	if err := withRemote(context.Background(), "main", nil); err == nil || !strings.Contains(err.Error(), "TGAGENT_SERVICE_KEY") {
		t.Fatalf("%v", err)
	}
}
