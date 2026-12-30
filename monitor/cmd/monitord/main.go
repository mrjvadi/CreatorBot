// monitord watches the platform: it hears the agents, reads their scrubbed
// error lines, probes the central services, keeps the history in its own
// database, tells the owner what broke and answers the operator panel.
//
//	monitord            run
//	monitord migrate    bring the database up to date and exit
//	monitord forget X   stop watching a central service that was removed
//	monitord recipients                 who gets alerts and may use the group bot
//	monitord recipients group ID...     replace the chats (none: clear)
//	monitord recipients allow ID...     replace the allowed people (none: clear)
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	agentv1 "github.com/mrjvadi/platform-contracts/agent/v1"
	monitorv1 "github.com/mrjvadi/platform-contracts/monitor/v1"
	productv1 "github.com/mrjvadi/platform-contracts/product/v1"
	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
	"github.com/mrjvadi/products/kit/migrate"

	"github.com/mrjvadi/monitor/internal/api"
	"github.com/mrjvadi/monitor/internal/collect"
	"github.com/mrjvadi/monitor/internal/store"
	"github.com/mrjvadi/monitor/internal/watch"
	"github.com/mrjvadi/monitor/migrations"
)

// serviceID is who monitord is to the services it asks.
const serviceID = "monitor"

const memoryLimit = 48 << 20

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	debug.SetMemoryLimit(memoryLimit)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := dispatch(ctx, os.Args[1:], log); err != nil {
		log.Error("monitord stopped", "err", err)
		stop()
		os.Exit(1) //nolint:gocritic // stop was called above
	}
}

func dispatch(ctx context.Context, args []string, log *slog.Logger) error {
	switch {
	case len(args) == 1 && args[0] == "migrate":
		return migrateUp(ctx, log)
	case len(args) == 2 && args[0] == "forget":
		return forget(ctx, args[1], log)
	case len(args) > 0 && args[0] == "recipients":
		return recipients(ctx, args[1:], os.Stdout)
	case len(args) > 0:
		return fmt.Errorf("usage: monitord [migrate | forget <service> | recipients [group|allow <id>...|none]]")
	}
	return run(ctx, log)
}

// forget is the group bot's /forget for an operator on the server.
func forget(ctx context.Context, name string, log *slog.Logger) error {
	cfg, err := environment()
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DSN)
	if err != nil {
		return err
	}
	defer st.Close()
	now := time.Now()
	result := "ok"
	err = st.Forget(ctx, name, now)
	if err != nil {
		result = "failed"
	}
	if recordErr := st.Record(ctx, store.Action{At: now, UserName: "cli", Action: "forget", Target: name, Result: result}); recordErr != nil {
		return recordErr
	}
	if err == nil {
		log.Info("no longer watched", "service", name)
	}
	return err
}

func migrateUp(ctx context.Context, log *slog.Logger) error {
	dsn := os.Getenv("MONITOR_MIGRATE_DSN")
	if dsn == "" {
		dsn = os.Getenv("MONITOR_DSN")
	}
	r := &migrate.Runner{
		DSN: dsn, LockKey: productv1.MigrateLockKey("monitor"), LockTimeout: time.Minute,
		FS: migrations.FS, Log: log, Product: "monitor", ProbeTable: "servers",
	}
	res, err := r.Up(ctx)
	if err == nil {
		log.Info("migrated", "applied", len(res.Applied), "at", res.AtVersion)
	}
	return err
}

func run(ctx context.Context, log *slog.Logger) error {
	cfg, err := environment()
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DSN)
	if err != nil {
		return err
	}
	defer st.Close()
	conn, err := natsx.Connect(cfg.NATSURL, "monitord", log, natsx.WithEnvAuth(), natsx.WithTimeout(15*time.Second))
	if err != nil {
		return err
	}
	defer conn.Close()

	token, err := followToken(ctx, &cfg, conn, log)
	if err != nil {
		return err
	}
	w, err := wire(cfg, st, conn, log)
	if err != nil {
		return err
	}
	if err := subscribe(conn, cfg, st, w.Collector, log); err != nil { //nolint:contextcheck // a handler gets its context from the bus
		return err
	}
	w.Edges = directory(cfg, conn).EdgeHealth
	if err := startBot(ctx, token, cfg, st, conn, w, log); err != nil {
		return err
	}
	health := make(chan error, 1)
	go func() { health <- botkit.ServeHealth(ctx, cfg.HealthAddr, st.Ping) }()
	log.Info("monitord running", "targets", len(cfg.Targets), "bot", token.Current().Value != "", "health", cfg.HealthAddr)
	w.Run(ctx)
	return <-health
}

func wire(cfg config, st *store.Store, conn *natsx.Conn, log *slog.Logger) (*watch.Watcher, error) {
	w := &watch.Watcher{
		Store: st, Targets: cfg.Targets, HTTP: &http.Client{}, Every: cfg.Every, Now: time.Now, Log: log,
		Collector: &collect.Collector{
			Store: st, Agents: agents{conn}, Now: time.Now, Log: log,
			Caller: agentv1.Caller{ServiceID: serviceID, ServiceKey: servicekey.Derive(cfg.Secret, serviceID)},
		},
	}
	w.Edges = directory(cfg, conn).EdgeHealth
	bot, err := newTelegramBot(cfg, log)
	if err != nil || bot == nil {
		return w, err
	}
	w.Deliverer = bot.deliverer(cfg, st, directory(cfg, conn), log)
	return w, nil
}

func subscribe(conn *natsx.Conn, cfg config, st *store.Store, c *collect.Collector, log *slog.Logger) error {
	err := conn.QueueRespond(agentv1.SubjHeartbeat, monitorv1.Queue, func(ctx context.Context, body []byte) (any, error) {
		hb, err := natsx.Decode[agentv1.Heartbeat](body)
		if err == nil {
			err = c.Heartbeat(ctx, hb)
		}
		if err != nil {
			log.Warn("heartbeat not recorded", "err", err)
		}
		return nil, nil
	})
	if err != nil {
		return err
	}
	a := &api.API{Store: st, Secret: cfg.Secret, Callers: cfg.Callers, Now: c.Now, Log: log}
	return a.Serve(conn)
}

// agents asks an agent over NATS.
type agents struct{ conn *natsx.Conn }

func (a agents) Observe(ctx context.Context, server string, req monitorv1.ObserveRequest) (monitorv1.ObserveReply, error) {
	return natsx.Request[monitorv1.ObserveRequest, monitorv1.ObserveReply](ctx, a.conn, monitorv1.ObserveSubject(server), req)
}
