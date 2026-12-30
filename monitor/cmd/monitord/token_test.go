package main

import (
	"context"
	"testing"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/products/kit/bottoken/bottokentest"

	"github.com/mrjvadi/monitor/internal/store"
	"github.com/mrjvadi/monitor/internal/testdb"
)

const saved = "8000000002:saved-saved-saved-saved-saved-saved"

// A monitor started without any token gets its bot from the first one saved,
// without a restart, and holds its alerts until then.
func TestTheFirstSavedTokenStartsTheBot(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bus := connect(t, testdb.NATS(t), "monitord")
	service := bottokentest.Serve(t, bus, pbotv1.Monitor)
	telegram := bottokentest.NewTelegram(t)
	st, err := store.Open(ctx, testdb.New(t).AppDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)

	cfg := config{Secret: secret, APIBase: telegram.URL, Lang: "fa"}
	token, err := followToken(ctx, &cfg, bus, quiet())
	if err != nil {
		t.Fatal(err)
	}
	w, err := wire(cfg, st, bus, quiet())
	if err != nil {
		t.Fatal(err)
	}
	if err := startBot(ctx, token, cfg, st, bus, w, quiet()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	if w.Deliverer == nil || !w.Muted() || len(telegram.Polls()) != 0 {
		t.Fatalf("without a token: deliverer %v, %d polls", w.Deliverer != nil, len(telegram.Polls()))
	}
	service.Save(saved)
	telegram.Switched(t, saved)
	if w.Muted() {
		t.Fatal("alerts are still held back")
	}
}
