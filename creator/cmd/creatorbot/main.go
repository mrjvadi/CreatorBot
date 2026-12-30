// creatorbot is the Telegram front end where a customer buys and manages the
// bots they rent. It is stateless: conversation state and confirm buttons live
// in Redis for minutes, everything else is asked of creator (and the wallet)
// over NATS. Settings of a rented bot stay in the web panel.
package main

import (
	"context"
	pbotv1 "github.com/mrjvadi/platform-contracts/pbot/v1"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/mrjvadi/platform-sdk-go/botkit"
	"github.com/mrjvadi/platform-sdk-go/botkit/emoji"
	"github.com/mrjvadi/platform-sdk-go/botkit/pbot"
	"github.com/mrjvadi/platform-sdk-go/natsx"
	"github.com/mrjvadi/platform-sdk-go/redisx"
	"github.com/mrjvadi/platform-sdk-go/servicekey"
	"github.com/mrjvadi/platform-sdk-go/tg"
	"github.com/mrjvadi/products/kit/bottoken"
	"github.com/mrjvadi/products/kit/pbotcast"

	"github.com/mrjvadi/creator/internal/botui"
	"github.com/mrjvadi/products/kit/botbuttons"
)

var version = "dev"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(log); err != nil {
		log.Error("creatorbot stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := loadConfig(osGet)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	conn, err := natsx.Connect(cfg.NATSURL, "creatorbot/"+version, log, natsx.WithEnvAuth())
	if err != nil {
		return err
	}
	defer conn.Close()
	be, err := botui.NewNATSBackend(conn, cfg.ServiceID, servicekey.Derive(cfg.HMACSecret, cfg.ServiceID))
	if err != nil {
		return err
	}

	rdb, err := redisx.Open(ctx, cfg.RedisURL, "creatorbot")
	if err != nil {
		return err
	}
	defer rdb.Close()

	var panelAuth *redisx.Client
	if cfg.PanelAuthRedisURL != "" {
		panelAuth, err = redisx.Open(ctx, cfg.PanelAuthRedisURL, "panel-auth")
		if err != nil {
			return err
		}
		defer panelAuth.Close()
	}
	switches := pbot.Connect(ctx, conn, pbotv1.Creator, cfg.HMACSecret, rdb, log)
	buttons, err := botbuttons.Platform(botui.Buttons(), switches, log)
	if err != nil {
		return err
	}
	tokens, err := bottoken.FromEnv(conn, "creatorbot", cfg.TelegramAPI, log)
	if err != nil {
		return err
	}
	names := tokens.Names(ctx)
	ui, err := botui.New(botui.Config{
		WalletName: names.Of(pbotv1.Wallet, cfg.WalletBotUsername), AdsName: names.Of(pbotv1.Ads, cfg.AdsBotUsername),
		Switches: switches, Buttons: buttons,
		Backend: be, Tokens: botui.TelegramChecker{Base: cfg.TelegramAPI},
		PanelAuth: panelAuth, SealSecret: cfg.HMACSecret, PanelURL: cfg.PanelURL, WalletBot: cfg.WalletBotUsername,
		AdsBot: cfg.AdsBotUsername, AutoRenewActive: cfg.AutoRenewActive,
	})
	if err != nil {
		return err
	}
	var opts []tg.Option
	if cfg.TelegramAPI != "" {
		opts = append(opts, tg.WithBase(cfg.TelegramAPI))
	}
	// The token the operator saved in the panel, else BOT_TOKEN.
	token := tokens.Follow(ctx, pbotv1.Creator, cfg.BotToken)
	api, err := tg.New(token.Current().Value, opts...)
	if err != nil {
		return err
	}
	emojiWriter := emoji.NewWriter(emoji.Default())
	emojiWriter.Log = log
	emojiWriter.Enabled = func(context.Context) bool { return switches.On(pbotv1.KeyCustomEmoji) }
	api.Wrap(emojiWriter.Middleware)
	bot, err := botkit.New(botkit.Config{
		Name: "creatorbot", Client: api, Router: ui.Router(), Log: log,
		Store:    botkit.NewRedisStore(rdb),
		StateTTL: 15 * time.Minute,
		// The confirm button carries the rented bot's token (sealed); 5 minutes
		// is the longest it is kept, and the screen says so.
		TokenTTL: 5 * time.Minute,
		Limiter:  botkit.NewLimiter(2, 8),
		ErrTable: ui.ErrTable(),
		Messages: ui.Messages(),
		// Real tables and folding sections, off until the operator turns it on.
		Sender: botkit.Sender{Rich: func() bool { return switches.On(pbotv1.KeyRichPages) }, Arrange: buttons.Arrange},
	})
	if err != nil {
		return err
	}
	go func() {
		if err := botkit.ServeHealth(ctx, cfg.HealthAddr,
			func(c context.Context) error { return rdb.Ping(c) },
			func(context.Context) error {
				if !conn.IsConnected() {
					return os.ErrClosed
				}
				return nil
			}); err != nil {
			log.Error("health server stopped", "err", err)
		}
	}()
	broadcasts, err := pbotcast.Start(ctx, pbotcast.NATS(conn, pbotv1.Creator, cfg.HMACSecret), api,
		func() bool { return switches.On(pbotv1.KeyBroadcast) }, log.With("loop", "broadcast"))
	if err != nil {
		return err
	}
	log.Info("creatorbot starting", "version", version)
	// Each token is a bot that has not been told its menu yet.
	err = token.Poll(ctx, api, func(ctx context.Context) error {
		announce(ctx, bot, ui, api, log)
		return bot.Run(ctx)
	})
	stop()
	broadcasts() // the person being sent to is written down first
	return err
}

// announce writes what Telegram shows about the bot: its command menu and its
// descriptions. A failure is logged; the bot runs without them.
func announce(ctx context.Context, bot *botkit.Bot, ui *botui.UI, api *tg.Client, log *slog.Logger) {
	if err := bot.SetCommands(ctx, ui.Commands()...); err != nil {
		log.Warn("could not set the bot commands", "err", err)
	}
	if err := ui.SetProfile(ctx, api); err != nil {
		log.Warn("could not set the bot description", "err", err)
	}
}
