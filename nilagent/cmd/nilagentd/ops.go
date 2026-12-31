package main

import (
	"log/slog"
	"time"

	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/nats-io/nats.go"

	"github.com/mrjvadi/nilagent/internal/bot"
	"github.com/mrjvadi/nilagent/internal/manage"
)

// operations is the way to nilopsd, nil without owners or a bus address. A bus
// that is down now is retried: the agent's other work does not wait for it.
// The second result closes the connection.
func operations(cfg config, log *slog.Logger) (*bot.Ops, func()) {
	if cfg.opsURL == "" || len(cfg.owners) == 0 {
		return nil, func() {}
	}
	conn, err := natsx.Connect(cfg.opsURL, "nilagentd", log, natsx.WithEnvAuth(), natsx.WithEnvIdentity(), natsx.WithTimeout(20*time.Second),
		natsx.WithNATSOptions(nats.RetryOnFailedConnect(true)))
	if err != nil {
		// The error can name the address, never the seed.
		log.Error("management is off: the bus was not reached", "err", err)
		return nil, func() {}
	}
	log.Info("management is set up", "owners", len(cfg.owners))
	return &bot.Ops{Broker: manage.Client{Conn: conn}, Owners: cfg.owners, PanelURL: cfg.panelURL}, conn.Close
}
