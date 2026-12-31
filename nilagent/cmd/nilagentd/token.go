package main

import (
	"context"
	"log/slog"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/products/kit/bottoken"
	"github.com/nats-io/nats.go"
)

// runBot runs the bot on the token the operator saved in the panel, else
// AGENT_BOT_TOKEN. Without a bus address it is the latter only.
func runBot(ctx context.Context, cfg config, p parts, log *slog.Logger) {
	var conn *natsx.Conn
	if cfg.opsURL != "" {
		c, err := natsx.Connect(cfg.opsURL, "nilagentd-token", log, natsx.WithEnvAuth(), natsx.WithEnvIdentity(), natsx.WithTimeout(5*time.Second),
			natsx.WithNATSOptions(nats.RetryOnFailedConnect(true)))
		if err != nil {
			log.Error("the saved token is not followed: the bus was not reached", "err", err)
		} else {
			conn = c
			defer conn.Close()
		}
	}
	svc, err := bottoken.FromEnv(conn, "nilagent", cfg.telegram, log)
	if err != nil {
		log.Error("the saved token is not followed", "err", err)
		p.bot.Run(ctx)
		return
	}
	token := svc.Follow(ctx, pbotv1.Nil, cfg.token)
	err = p.bot.RunSessions(ctx, func(ctx context.Context, serve func(context.Context) error) error {
		return token.Poll(ctx, p.client, serve)
	})
	if err != nil {
		log.Error("the bot stopped", "err", err)
	}
}
