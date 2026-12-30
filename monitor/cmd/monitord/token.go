package main

import (
	"context"
	"log/slog"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/bottoken"

	"github.com/mrjvadi/monitor/internal/store"
	"github.com/mrjvadi/monitor/internal/watch"
)

// noTokenYet fills the client until a first token is saved; Telegram is never
// asked with it (the follower runs no bot without a token).
const noTokenYet = "0:unset"

// followToken takes the token the operator saved in the panel, else
// MONITOR_BOT_TOKEN, and gives the config the one client that the alerts and
// the group bot share, so a change reaches both. Without either there is a bot
// all the same: the first token saved starts it.
func followToken(ctx context.Context, cfg *config, conn *natsx.Conn, log *slog.Logger) (*bottoken.Follower, error) {
	svc, err := bottoken.FromEnv(conn, serviceID, cfg.APIBase, log)
	if err != nil {
		return nil, err
	}
	token := svc.Follow(ctx, pbotv1.Monitor, cfg.BotToken)
	cfg.BotToken = token.Current().Value
	var opts []tg.Option
	if cfg.APIBase != "" {
		opts = append(opts, tg.WithBase(cfg.APIBase))
	}
	first := cfg.BotToken
	if first == "" {
		first = noTokenYet
	}
	cfg.client, err = tg.New(first, opts...)
	return token, err
}

// startBot runs the group bot on the current token and holds the alerts back
// while there is none.
func startBot(ctx context.Context, token *bottoken.Follower, cfg config, st *store.Store, conn *natsx.Conn, w *watch.Watcher, log *slog.Logger) error {
	bot, err := newTelegramBot(cfg, log)
	if err != nil || bot == nil {
		return err
	}
	w.Muted = func() bool { return token.Current().Value == "" }
	go func() {
		err := token.Poll(ctx, bot.client, func(ctx context.Context) error {
			bot.run(ctx, cfg, st, conn, log)
			return nil
		})
		if err != nil {
			log.Error("the group bot stopped", "err", err)
		}
	}()
	return nil
}
