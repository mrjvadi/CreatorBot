// groupwatchd is the group watcher: a Telegram bot that publishers add as
// admin to their groups. It posts ads and asks the owner's approval for the ads
// service, and in silence measures how alive the group is, keeping no message
// text (README.md).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	publisherv1 "github.com/mrjvadi/platform-contracts/publisher/v1"
	servicev1 "github.com/mrjvadi/platform-contracts/service/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/groupwatch/internal/publish"
	"github.com/mrjvadi/groupwatch/internal/store"
	"github.com/mrjvadi/groupwatch/internal/watch"
)

var version = "dev"

func main() { os.Exit(realMain()) }

func realMain() int {
	cfg, err := loadConfig()
	level := slog.LevelInfo
	if err == nil {
		level = cfg.LogLevel
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	if err != nil {
		log.Error("groupwatchd stopped", "err", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, log); err != nil {
		log.Error("groupwatchd stopped", "err", err)
		return 1
	}
	return 0
}

// app is the wired service.
type app struct {
	cfg    config
	log    *slog.Logger
	client *tg.Client
	st     *store.Store
	conn   *natsx.Conn
	w      *watch.Watcher
	p      *publish.Publisher
	botID  int64
}

func (a *app) close() {
	a.conn.Close()
	a.st.Close()
}

// build connects everything and registers the request subjects.
func build(ctx context.Context, cfg config, log *slog.Logger) (*app, error) {
	botID, err := cfg.botID()
	if err != nil {
		return nil, err
	}
	var opts []tg.Option
	if cfg.APIBase != "" {
		opts = append(opts, tg.WithBase(cfg.APIBase))
	}
	client, err := tg.New(cfg.BotToken, opts...)
	if err != nil {
		return nil, err
	}
	st, err := store.Open(ctx, cfg.PostgresDSN)
	if err != nil {
		return nil, err
	}
	conn, err := natsx.Connect(cfg.NATSURL, "groupwatchd/"+version, log, natsx.WithEnvAuth(), natsx.WithEnvIdentity())
	if err != nil {
		st.Close()
		return nil, err
	}
	bot := strconv.FormatInt(botID, 10)
	a := &app{cfg: cfg, log: log, client: client, st: st, conn: conn, botID: botID,
		w: watch.New(&watch.Watcher{Store: st, Bus: conn, TG: client, Bot: bot, BotID: botID, Log: log, NewIDFloor: cfg.NewIDFloor}),
		p: publish.New(&publish.Publisher{Store: st, TG: client, Bus: conn, Bot: bot, Log: log}),
	}
	if err := a.w.Load(ctx); err != nil {
		a.close()
		return nil, err
	}
	if err := serve(conn, a.p, bot, log); err != nil {
		a.close()
		return nil, err
	}
	return a, nil
}

func run(parent context.Context, cfg config, log *slog.Logger) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	a, err := build(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer a.close()
	identity := servicev1.Identity{Name: "groupwatch", Version: version, Instance: cfg.Instance}
	if err := identity.Validate(); err != nil {
		return err
	}
	srv := &http.Server{Addr: cfg.HealthAddr, Handler: newHealth(identity, a.conn, func() error { return a.st.Pool().Ping(ctx) }), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("health server", "err", err)
		}
	}()
	var bg sync.WaitGroup
	fatal := make(chan error, 1)
	startLoops(ctx, &bg, a, fatal)
	log.Info("groupwatchd running", "version", version, "bot_id", a.botID, "health", cfg.HealthAddr)

	var runErr error
	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case runErr = <-fatal:
	}
	cancel()
	bg.Wait()
	shutdown, stopShutdown := context.WithTimeout(context.WithoutCancel(parent), 15*time.Second)
	defer stopShutdown()
	_ = srv.Shutdown(shutdown)
	return runErr
}

// serve answers the ads service's requests for this one bot. The subjects name
// the bot's id, so a request meant for another bot never reaches this one.
func serve(conn *natsx.Conn, p *publish.Publisher, bot string, log *slog.Logger) error {
	q := publisherv1.QueueGroupWatch
	routes := []struct {
		subject string
		h       natsx.Handler
	}{
		{publisherv1.PostSubject(publisherv1.BotGroup, bot), publish.Handle(log, "post", p.Post)},
		{publisherv1.UnpostSubject(publisherv1.BotGroup, bot), publish.Handle(log, "unpost", p.Unpost)},
		{publisherv1.AskSubject(publisherv1.BotGroup, bot), publish.Handle(log, "ask", p.Ask)},
	}
	for _, r := range routes {
		if err := conn.QueueRespond(r.subject, q, r.h); err != nil {
			return err
		}
		log.Info("serving", "subject", r.subject, "queue", q)
	}
	return nil
}

// startLoops starts the update poller, the periodic work and the ask expiry.
func startLoops(ctx context.Context, bg *sync.WaitGroup, a *app, fatal chan<- error) {
	w, p, cfg, log := a.w, a.p, a.cfg, a.log
	r := router{w: w, p: p}
	bg.Add(3)
	go func() {
		defer bg.Done()
		if _, err := a.client.GetMe(ctx); err != nil {
			log.Warn("getMe failed", "err", err)
		}
		err := tg.Poll(ctx, tg.PollConfig{Source: a.client, Allowed: watch.Allowed(), Handle: r.handle,
			OnError: func(err error) { log.Warn("telegram updates", "err", err) }})
		if err != nil {
			select {
			case fatal <- err:
			default:
			}
		}
	}()
	go func() {
		defer bg.Done()
		w.SampleMembers(ctx)
		w.ReportDaily(ctx)
		w.Run(ctx, cfg.FlushEvery, cfg.HourlyTick)
	}()
	go func() {
		defer bg.Done()
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				p.Expire(ctx)
			}
		}
	}()
}
