package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/netguard"
	"github.com/mrjvadi/products/kit/bottoken/bottokentest"

	"github.com/mrjvadi/nilagent/internal/store"
	"github.com/mrjvadi/nilagent/internal/testdb"
)

// nilagentd polls the token saved in the panel, one bot at a time, and goes
// back to AGENT_BOT_TOKEN when the saved one is removed.
func TestTheBotFollowsTheSavedToken(t *testing.T) {
	const own, saved = "8000000001:own-own-own-own-own-own-own-own-own", "8000000002:saved-saved-saved-saved-saved-saved"
	ctx, cancel := context.WithCancel(context.Background())
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	bus := bottokentest.Bus(t)
	conn, err := natsx.Connect(bus, "test", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Close)
	service := bottokentest.Serve(t, conn, pbotv1.Nil)
	telegram := bottokentest.NewTelegram(t)
	st, err := store.Open(ctx, testdb.New(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	m := env()
	m["TELEGRAM_API_BASE"], m["OPS_NATS_URL"] = telegram.URL, bus
	cfg, err := load(m)
	if err != nil {
		t.Fatal(err)
	}
	cfg.token = own
	p, err := wire(cfg, st, &netguard.Guard{}, nil, log)
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() { defer close(done); runBot(ctx, cfg, p, log) }()
	telegram.Switched(t, own)
	service.Save(saved)
	telegram.Switched(t, saved)
	service.Save("")
	deadline := time.Now().Add(30 * time.Second)
	for polls := telegram.Polls(); polls[len(polls)-1] != own; polls = telegram.Polls() {
		if time.Now().After(deadline) {
			t.Fatal("never went back")
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("did not stop")
	}
}
