package main

import (
	"context"
	"log/slog"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/products/kit/bottoken"

	"github.com/mrjvadi/panel/internal/hub"
	"github.com/mrjvadi/panel/internal/hubbot"
)

// followLogin makes the login bot follow the token the operator saved for
// creatorbot, else HUB_BOT_TOKEN.
func followLogin(cfg config, conn *natsx.Conn, hc *hub.Config, log *slog.Logger) (*bottoken.Follower, error) {
	svc, err := bottoken.FromEnv(conn, "panel", cfg.telegramAPI, log)
	if err != nil {
		return nil, err
	}
	f := svc.Follow(context.Background(), pbotv1.Creator, cfg.botToken)
	hc.Bot = loginBotOf(f, cfg.botUsername)
	hc.Live = svc.Names(context.Background()).Live
	return f, nil
}

// loginBotOf is the follower's bot; HUB_BOT_USERNAME names the environment's.
func loginBotOf(f *bottoken.Follower, envUsername string) func() (string, string) {
	return func() (string, string) {
		t := f.Current()
		if !t.Saved || t.Username == "" {
			return t.Value, envUsername
		}
		return t.Value, t.Username
	}
}

// watchLogin keeps the login token current, and runs the hub bot's poller
// (HUB_BOT_POLL), one at a time, on it.
func watchLogin(ctx context.Context, f *bottoken.Follower, poller *hubbot.Poller, log *slog.Logger) {
	switch {
	case poller == nil && f == nil:
	case poller == nil:
		go f.Watch(ctx, func(bottoken.Token) {})
	case f == nil:
		go poller.Run(ctx)
	default:
		go func() {
			err := f.Poll(ctx, poller.Bot, func(ctx context.Context) error { poller.Run(ctx); return nil })
			if err != nil {
				log.Error("the hub bot stopped", "err", err)
			}
		}()
	}
}
