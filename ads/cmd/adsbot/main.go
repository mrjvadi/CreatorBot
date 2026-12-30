// adsbot is the advertiser's Telegram bot: a stateless front end over the
// ads service (campaigns) and the wallet (balance), reached only over NATS.
// It has no database; conversation state and confirm tokens live in Redis.
package main

import (
	"context"
	"fmt"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/redisx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/bottoken"
	"github.com/mrjvadi/products/kit/pbotcast"

	"github.com/mrjvadi/ads/internal/botui"
	"github.com/mrjvadi/products/kit/botbuttons"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("adsbot stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	rdb, err := redisx.Open(ctx, cfg.RedisURL, "adsbot")
	if err != nil {
		return fmt.Errorf("redis: %w", err)
	}
	defer rdb.Close()
	conn, err := natsx.Connect(cfg.NATSURL, "adsbot/"+version, log, natsx.WithEnvAuth())
	if err != nil {
		return err
	}
	defer conn.Close()
	backend, err := botui.NewNATS(conn, cfg.ServiceID, servicekey.Derive(cfg.HMACSecret, cfg.ServiceID))
	if err != nil {
		return err
	}
	var tgOpts []tg.Option
	if cfg.TelegramAPI != "" {
		tgOpts = append(tgOpts, tg.WithBase(cfg.TelegramAPI))
	}
	tokens, err := bottoken.FromEnv(conn, "adsbot", cfg.TelegramAPI, log)
	if err != nil {
		return err
	}
	// The token the operator saved in the panel, else BOT_TOKEN.
	token := tokens.Follow(ctx, pbotv1.Ads, cfg.BotToken)
	api, err := tg.New(token.Current().Value, tgOpts...)
	if err != nil {
		return err
	}
	switches := pbot.Connect(ctx, conn, pbotv1.Ads, cfg.HMACSecret, rdb, log)
	emojiWriter := emoji.NewWriter(emoji.Default())
	emojiWriter.Log = log
	emojiWriter.Enabled = func(context.Context) bool { return switches.On(pbotv1.KeyCustomEmoji) }
	api.Wrap(emojiWriter.Middleware)
	buttons, err := botbuttons.Platform(botui.Buttons(), switches, log)
	if err != nil {
		return err
	}
	names := tokens.Names(ctx)
	ui, err := botui.New(backend, botui.Config{WalletName: names.Of(pbotv1.Wallet, cfg.WalletBot), CreatorName: names.Of(pbotv1.Creator, cfg.CreatorBot), Buttons: buttons, Switches: switches, Asset: cfg.Asset, WalletBot: cfg.WalletBot, CreatorBot: cfg.CreatorBot, Log: log, Chats: api, Photos: api})
	if err != nil {
		return err
	}
	bot, err := botkit.New(botkit.Config{
		Name: "adsbot", Client: api, Router: ui.Router(), Log: log,
		Store: botkit.NewRedisStore(rdb), ErrTable: botui.ErrTable(), Messages: botui.Messages(),
		Limiter: botkit.NewLimiter(2, 6),
	})
	if err != nil {
		return err
	}
	bot.Sender().Rich = richPages(switches)
	bot.Sender().Arrange = buttons.Arrange
	go func() {
		if err := botkit.ServeHealth(ctx, cfg.HealthAddr,
			func(context.Context) error {
				if !conn.IsConnected() {
					return fmt.Errorf("nats down")
				}
				return nil
			},
			rdb.Ping,
		); err != nil {
			log.Error("health server", "err", err)
		}
	}()
	broadcasts, err := pbotcast.Start(ctx, pbotcast.NATS(conn, pbotv1.Ads, cfg.HMACSecret), api,
		func() bool { return switches.On(pbotv1.KeyBroadcast) }, log.With("loop", "broadcast"))
	if err != nil {
		return err
	}
	log.Info("adsbot starting", "version", version, "asset", cfg.Asset)
	// Each token is a bot that has not been told its menu yet.
	err = token.Poll(ctx, api, func(ctx context.Context) error {
		register(ctx, log, bot, api)
		return bot.Run(ctx)
	})
	stop()
	broadcasts() // the person being sent to is written down first
	return err
}

// register puts the command menu and the profile texts on the bot; a failure
// only loses them until the next start.
func register(ctx context.Context, log *slog.Logger, bot *botkit.Bot, api *tg.Client) {
	if err := bot.SetCommands(ctx, botui.Commands()...); err != nil {
		log.Warn("could not register the command menu", "err", err)
	}
	if err := botui.Describe(ctx, api); err != nil {
		log.Warn("could not set the bot's description", "err", err)
	}
}

// richPages is the operator's switch for the rich form of screens.
func richPages(switches *pbot.Client) func() bool {
	return func() bool { return switches.On(pbotv1.KeyRichPages) }
}
