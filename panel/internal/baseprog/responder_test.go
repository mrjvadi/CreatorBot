package baseprog

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"

	errorsv1 "github.com/mrjvadi/platform-contracts/errors/v1"
	panelv1 "github.com/mrjvadi/platform-contracts/panel/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
)

func startServer(t *testing.T) string {
	t.Helper()
	s, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server did not start")
	}
	t.Cleanup(s.Shutdown)
	return s.ClientURL()
}

func TestKeysResolveOverARealServer(t *testing.T) {
	url := startServer(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	// The baseProg bus: a fake weather and currency responder on a real server.
	bp, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer bp.Close()
	_, _ = bp.Subscribe("svc.v1.weather.current", func(m *nats.Msg) {
		_ = m.Respond([]byte(`{"current":{"temperature":11.4,"weather_code":0}}`))
	})
	_, _ = bp.Subscribe("svc.v1.currency.symbols", func(m *nats.Msg) {
		_ = m.Respond([]byte(`{"symbols":[{"symbol":"usd","label":"دلار"}]}`))
	})
	_, _ = bp.Subscribe("svc.v1.currency.symbol", func(m *nats.Msg) {
		_ = m.Respond([]byte(`{"price":177250,"currency":"IRT"}`))
	})
	resolver := NewResolver(NewGateway(bp, nil), nil)

	panelConn, err := natsx.Connect(url, "panel-test", log)
	if err != nil {
		t.Fatal(err)
	}
	defer panelConn.Close()
	if err := ServeKeys(panelConn, resolver); err != nil {
		t.Fatal(err)
	}
	productConn, err := natsx.Connect(url, "product-test", log)
	if err != nil {
		t.Fatal(err)
	}
	defer productConn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reply, err := natsx.Request[panelv1.ResolveRequest, panelv1.ResolveReply](ctx, productConn, panelv1.SubjKeysResolve,
		panelv1.ResolveRequest{Keys: []string{"currency.usd", "weather.tehran", "weather.atlantis", "news.latest"}})
	if err != nil {
		t.Fatal(err)
	}
	if reply.Values["currency.usd"] != "۱۷۷٬۲۵۰" || reply.Values["weather.tehran"] != "۱۱ درجه، صاف" {
		t.Fatalf("%+v", reply)
	}
	if len(reply.Unknown) != 1 || reply.Unknown[0] != "weather.atlantis" || len(reply.Unavailable) != 1 || reply.Unavailable[0] != "news.latest" {
		t.Fatalf("unknown/unavailable: %+v", reply)
	}

	// Requests outside the limits are refused with an invalid-argument error.
	tooMany := make([]string, panelv1.MaxKeysPerRequest+1)
	for i := range tooMany {
		tooMany[i] = "currency.usd"
	}
	for name, req := range map[string]panelv1.ResolveRequest{
		"too many": {Keys: tooMany}, "empty": {}, "long key": {Keys: []string{string(make([]byte, 65))}},
	} {
		_, err := natsx.Request[panelv1.ResolveRequest, panelv1.ResolveReply](ctx, productConn, panelv1.SubjKeysResolve, req)
		if errorsv1.CodeOf(err) != errorsv1.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A malformed body is an error reply, never a hang.
	m, err := bp.RequestWithContext(ctx, panelv1.SubjKeysResolve, []byte(`not json`))
	if err != nil || len(m.Data) == 0 {
		t.Fatalf("%v", err)
	}
}
