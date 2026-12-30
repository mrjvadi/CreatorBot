package bottoken

import (
	"context"
	"log/slog"
	"time"

	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/tg"

	"github.com/mrjvadi/products/kit/secretbox"
)

// KeyEnv is the host variable with the key that seals platform bot tokens.
const KeyEnv = "PLATFORMBOT_TOKEN_KEY"

// Service is who follows: one process and where it reaches the platform.
type Service struct {
	Conn *natsx.Conn // nil: the environment's tokens only
	Name string      // one of pbotv1.TokenServices
	Box  *secretbox.Box
	// TelegramAPI replaces api.telegram.org (tests).
	TelegramAPI string
	Log         *slog.Logger
}

// FromEnv builds the Service of one process, with the key of the host's
// environment (KeyEnv). Without a key a saved token cannot be opened and the
// environment's stays; a malformed key is an error.
func FromEnv(conn *natsx.Conn, name, telegramAPI string, log *slog.Logger) (Service, error) {
	box, err := secretbox.FromEnv(KeyEnv)
	if err != nil {
		return Service{}, err
	}
	return Service{Conn: conn, Name: name, Box: box, TelegramAPI: telegramAPI, Log: log}, nil
}

// Follow builds the follower of bot and takes its saved token. Without a bus
// it stays on env.
func (s Service) Follow(ctx context.Context, bot, env string) *Follower {
	f := New(Config{Bot: bot, Service: s.Name, Env: env, Box: s.Box, Log: s.Log, Fetch: s.fetch(bot), Me: s.me})
	if s.Conn != nil {
		f.Start(ctx)
	}
	return f
}

func (s Service) fetch(bot string) func(context.Context, pbotv1.TokenRequest) (pbotv1.TokenReply, error) {
	return func(ctx context.Context, req pbotv1.TokenRequest) (pbotv1.TokenReply, error) {
		if s.Conn == nil {
			return pbotv1.TokenReply{}, errNoBus
		}
		return natsx.Request[pbotv1.TokenRequest, pbotv1.TokenReply](ctx, s.Conn, pbotv1.SubjToken(bot), req)
	}
}

const meTimeout = 8 * time.Second

func (s Service) me(ctx context.Context, token string) (tg.User, error) {
	var opts []tg.Option
	if s.TelegramAPI != "" {
		opts = append(opts, tg.WithBase(s.TelegramAPI))
	}
	client, err := tg.New(token, opts...)
	if err != nil {
		return tg.User{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, meTimeout)
	defer cancel()
	return client.GetMe(ctx)
}
